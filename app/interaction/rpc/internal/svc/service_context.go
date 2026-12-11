package svc

import (
	"context"

	"go_zero-tiktok/app/interaction/rpc/internal/config"
	commentdomain "go_zero-tiktok/app/interaction/rpc/internal/domain"
	"go_zero-tiktok/app/interaction/rpc/internal/domain/cache"
	"go_zero-tiktok/app/interaction/rpc/internal/domain/interaction"
	"go_zero-tiktok/app/interaction/rpc/internal/domain/worker"
	"go_zero-tiktok/pkg/dbx"
	appkafka "go_zero-tiktok/pkg/kafka"

	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/core/stores/redis"
	"gorm.io/gorm"
)

// ServiceContext 聚合 interaction RPC 的所有基础设施与领域服务。
type ServiceContext struct {
	Config             config.Config
	DB                 *gorm.DB
	Rdb                *redis.Redis
	Dal                *Repositories
	CommentService     *commentdomain.CommentService
	InteractionService *interaction.InteractionService

	likeCache         *cache.LikeCountCache
	likeCountSyncer   *worker.LikeCountSyncer
	consumerUnit      *appkafka.MultiTopicConsumerUnit
	likeEventProducer interaction.LikeEventProducer
}

// NewServiceContext 初始化 interaction RPC 服务上下文。
func NewServiceContext(c config.Config) *ServiceContext {
	db := dbx.MustOpen(c.DataSource, c.DBPool) // 配好连接池

	rdb := redis.MustNewRedis(c.AppRedis)

	dalRepo := NewRepositories(db)

	// MySQL 仓储同时是 Redis 数据丢失后的重建来源
	likeCache := cache.NewLikeCountCache(rdb, dalRepo.VideoInteraction)

	// Kafka 生产者：未启用或未配置时传 nil，InteractionService 内部回退到同步更新。
	var producer interaction.LikeEventProducer
	if c.Kafka.Enable && len(c.Kafka.Brokers) > 0 && c.Kafka.Brokers[0] != "" {
		kafkaProducer := NewKafkaLikeEventProducer(c.Kafka.Brokers, c.Kafka.Topic)
		kafkaProducer.WatchErrors()
		producer = kafkaProducer
	}

	interactionService := interaction.NewInteractionService(
		dalRepo.VideoInteraction,
		dalRepo.VideoStat,
		likeCache,
		producer,
	)

	ctx := &ServiceContext{
		Config:             c,
		DB:                 db,
		Rdb:                rdb,
		Dal:                dalRepo,
		CommentService:     commentdomain.NewCommentService(dalRepo.Comment, dalRepo.VideoStat),
		InteractionService: interactionService,
		likeCache:          likeCache,
		likeEventProducer:  producer,
	}

	// Kafka 消费者与后台 syncer 仅在启用时启动。
	if c.Kafka.Enable && len(c.Kafka.Brokers) > 0 && c.Kafka.Brokers[0] != "" {
		ctx.startKafkaConsumer(c)
	}

	// 点赞/收藏落库的同步器：定期把 Redis 里变过的视频写回 MySQL（etc 里默认开启）。
	if c.LikeSync.Enable {
		// 多副本时只有一个副本在同步；锁 60 秒过期，副本挂了别人最多等 60 秒接手
		lock := redis.NewRedisLock(rdb, "lock:worker:like-sync")
		lock.SetExpire(60)
		opts := []worker.SyncerOption{worker.WithSyncLocker(lock)}
		if c.LikeSync.Interval > 0 {
			opts = append(opts, worker.WithSyncInterval(c.LikeSync.Interval))
		}
		if c.LikeSync.BatchSize > 0 {
			opts = append(opts, worker.WithBatchSize(c.LikeSync.BatchSize))
		}
		ctx.likeCountSyncer = worker.NewLikeCountSyncer(likeCache, dalRepo.VideoInteraction, dalRepo.VideoStat, opts...)
		ctx.likeCountSyncer.Start(context.Background())
	}

	return ctx
}

// startKafkaConsumer 启动 Kafka 消费者：消费点赞/收藏事件并标记脏集合，
// 由 LikeCountSyncer 统一批量 flush 到 MySQL，避免单条消息触发一次 DB 写。
func (ctx *ServiceContext) startKafkaConsumer(c config.Config) {
	handler := interaction.NewLikeEventHandler(ctx.likeCache)

	workerCount := c.Kafka.WorkerCount
	if workerCount <= 0 {
		workerCount = appkafka.DefaultConsumerWorkerCount
	}
	queueSize := c.Kafka.QueueSize
	if queueSize <= 0 {
		queueSize = appkafka.DefaultConsumerQueueSize
	}

	configs := []appkafka.ConsumerTopicConfig{{Topic: c.Kafka.Topic}}
	ctx.consumerUnit = appkafka.NewMultiTopicConsumerUnitFromConfigs(
		configs,
		c.Kafka.Brokers,
		c.Kafka.GroupID,
		handler,
		workerCount,
		queueSize,
		appkafka.RetryConfig{
			MaxRetry: 3,
			OnFailure: func(c context.Context, msg *appkafka.Event, err error) error {
				// 消费失败兜底：记录日志并告警。最终一致性由 LikeSync（Redis dirty-set 同步器）保证。
				logx.Errorf("kafka like event consume failed after retries: %v", err)
				return nil
			},
		},
	)
	ctx.consumerUnit.Start(context.Background())
}

// Close 优雅关闭后台资源。
func (ctx *ServiceContext) Close() {
	if ctx.likeCountSyncer != nil {
		ctx.likeCountSyncer.Stop()
	}
	if ctx.consumerUnit != nil {
		ctx.consumerUnit.Stop()
	}
	if ctx.likeEventProducer != nil {
		_ = ctx.likeEventProducer.Close()
	}
}
