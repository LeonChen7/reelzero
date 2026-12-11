package svc

import (
	"context"
	"time"

	communicationservice "go_zero-tiktok/app/communication/rpc/communicationservice"
	"go_zero-tiktok/app/gateway/api/internal/config"
	"go_zero-tiktok/app/gateway/api/internal/middleware"
	"go_zero-tiktok/app/gateway/api/internal/xray"
	interactionservice "go_zero-tiktok/app/interaction/rpc/interactionservice"
	"go_zero-tiktok/app/user/rpc/secretmethods"
	"go_zero-tiktok/app/user/rpc/userservice"
	"go_zero-tiktok/app/video/rpc/videoservice"

	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/core/stores/redis"
	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/zrpc"
)

type ServiceContext struct {
	Config                 config.Config
	UserRpc                userservice.UserService
	VideoRpc               videoservice.VideoService
	InteractionRpc         interactionservice.InteractionService
	CommunicationRpc       communicationservice.CommunicationService
	RateLimit              rest.Middleware
	hotScoreRecalcProducer HotScoreRecalcProducer
	TrackingEventProducer  TrackingEventProducer
	// Background 请求返回之后再做的事（通知等），有界并发
	Background *BackgroundTasks
	// Fanout 发布视频后的关注流扇出。单独一个池子：一次扇出要翻几页粉丝、写上万个收件箱，
	// 比通知慢得多，混在一起会把通知挤掉
	Fanout              *BackgroundTasks
	followInboxProducer FollowInboxProducer
}

func NewServiceContext(c config.Config) *ServiceContext {
	// 客户端这边也一样：调用失败或变慢时，go-zero 会把请求（慢调用连响应一起）写进日志
	for _, m := range secretmethods.Methods {
		zrpc.DontLogClientContentForMethod(m)
	}
	ctx := &ServiceContext{
		Config:           c,
		UserRpc:          userservice.NewUserService(newRpcClient(c.UserRpc)),
		VideoRpc:         videoservice.NewVideoService(newRpcClient(c.VideoRpc)),
		InteractionRpc:   interactionservice.NewInteractionService(newRpcClient(c.InteractionRpc)),
		CommunicationRpc: communicationservice.NewCommunicationService(newRpcClient(c.CommunicationRpc)),
		RateLimit:        newRateLimit(c.RateLimit),
		// 8 个 worker、最多排队 1000 个任务、每个任务最多 5 秒
		Background: NewBackgroundTasks(8, 1000, 5*time.Second),
		// 2 个 worker、最多排队 100 次发布、每次扇出最多 30 秒
		Fanout: NewBackgroundTasks(2, 100, 30*time.Second),
		// Kafka 没启用时也要有一个实现，否则埋点接口会在 nil 接口上调方法直接 panic
		TrackingEventProducer: noopTrackingEventProducer{},
	}

	// Kafka 热度分重算事件生产者：未启用或未配置时回退到同步 RPC。
	if c.Kafka.Enable && len(c.Kafka.Brokers) > 0 && c.Kafka.Brokers[0] != "" {
		producer := NewKafkaHotScoreRecalcProducer(c.Kafka.Brokers, c.Kafka.Topic)
		producer.WatchErrors()
		ctx.hotScoreRecalcProducer = producer

		trackingProducer := NewKafkaTrackingEventProducer(c.Kafka.Brokers, c.Kafka.TrackingTopic)
		trackingProducer.WatchErrors()
		ctx.TrackingEventProducer = trackingProducer

		followProducer := NewKafkaFollowInboxProducer(c.Kafka.Brokers, c.Kafka.FollowTopic)
		followProducer.WatchErrors()
		ctx.followInboxProducer = followProducer
	}

	return ctx
}

// newRateLimit 装配限流中间件：解析受信任代理网段，按需接入 Redis。
func newRateLimit(c config.RateLimitConfig) rest.Middleware {
	resolver, err := middleware.NewIPResolver(c.TrustedProxies)
	logx.Must(err)

	opts := middleware.RateLimitOptions{
		Quota:         c.Quota,
		PeriodSeconds: c.PeriodSeconds,
		Resolver:      resolver,
	}
	if c.RedisHost != "" {
		opts.Store = redis.MustNewRedis(redis.RedisConf{Host: c.RedisHost, Type: c.RedisType, Pass: c.RedisPass})
	}
	return middleware.NewRateLimitMiddleware(opts).Handle
}

// TriggerHotScoreRecalc 触发视频热度分重算（非关键路径）。
// 优先通过 Kafka 发送事件解耦 Gateway 与 video.rpc；Kafka 未启用时回退到同步 RPC。
// 由 gateway 在点赞/收藏/评论等互动事件成功后调用，失败仅记日志不影响主流程。
func (s *ServiceContext) TriggerHotScoreRecalc(ctx context.Context, videoID int64) {
	if videoID == 0 {
		return
	}

	if s.hotScoreRecalcProducer != nil {
		if err := s.hotScoreRecalcProducer.Send(ctx, videoID); err != nil {
			logx.Errorf("send hot score recalc event failed, video_id=%d: %v", videoID, err)
		}
		return
	}

	// 降级：Kafka 未启用时同步调用 video.rpc（仍不阻塞请求路径外的地方，但避免业务 goroutine）。
	callCtx, cancel := context.WithTimeout(ctx, time.Second*3)
	defer cancel()
	if _, err := s.VideoRpc.RecalculateHotScore(callCtx, &videoservice.RecalculateHotScoreRequest{
		VideoId: videoID,
	}); err != nil {
		logx.Errorf("RecalculateHotScore sync fallback failed, video_id=%d: %v", videoID, err)
	}
}

// SyncFollowInbox 关注 / 取关成功后，通知 video.rpc 修正关注者的收件箱。
// 走 Kafka：关注流少了或多了视频是用户看得见的错误，事件要能扛住 video.rpc 暂时不可用。
// Kafka 没启用时不做，关注流只是少了回填、多了取关的人的旧视频。
func (s *ServiceContext) SyncFollowInbox(ctx context.Context, userID, authorID int64, follow bool) {
	if s.followInboxProducer == nil || userID == 0 || authorID == 0 {
		return
	}
	if err := s.followInboxProducer.Send(ctx, userID, authorID, follow); err != nil {
		logx.WithContext(ctx).Errorf("send follow inbox event failed, user=%d author=%d follow=%v: %v", userID, authorID, follow, err)
	}
}

// Close 优雅关闭 Gateway 侧资源。先等后台任务做完，再关 Kafka 生产者。
func (s *ServiceContext) Close() {
	if s.Background != nil {
		s.Background.Close()
	}
	if s.Fanout != nil {
		s.Fanout.Close()
	}
	if s.followInboxProducer != nil {
		_ = s.followInboxProducer.Close()
	}
	if s.hotScoreRecalcProducer != nil {
		_ = s.hotScoreRecalcProducer.Close()
	}
	if s.TrackingEventProducer != nil {
		_ = s.TrackingEventProducer.Close()
	}
}

// newRpcClient swaps go-zero's built-in client breaker for xray.BreakerInterceptor,
// the same breaker with metrics, so the X-ray mode can show when one opens.
func newRpcClient(c zrpc.RpcClientConf) zrpc.Client {
	c.Middlewares.Breaker = false
	return zrpc.MustNewClient(c, zrpc.WithUnaryClientInterceptor(xray.BreakerInterceptor))
}
