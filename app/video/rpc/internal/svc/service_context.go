package svc

import (
	"context"
	"sync"
	"time"

	"go_zero-tiktok/app/video/rpc/internal/config"
	videodomain "go_zero-tiktok/app/video/rpc/internal/domain"
	feedpkg "go_zero-tiktok/app/video/rpc/internal/domain/feed"
	"go_zero-tiktok/app/video/rpc/internal/domain/worker"
	"go_zero-tiktok/pkg/dbx"
	"go_zero-tiktok/pkg/event"
	appkafka "go_zero-tiktok/pkg/kafka"
	"go_zero-tiktok/pkg/storage"

	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/core/stores/redis"
	"gorm.io/gorm"
)

// ServiceContext 聚合 video RPC 的所有基础设施与领域服务。
type ServiceContext struct {
	Config            config.Config
	DB                *gorm.DB
	Redis             *redis.Redis
	Dal                *Repositories
	VideoService       *videodomain.VideoService
	PlaybackQoSService *videodomain.PlaybackQoSService
	Storage            *StorageAdapter
	HotScoreCleaner        *worker.HotScoreCleaner
	QoSAggregator          *worker.QoSAggregator
	consumerUnit           *appkafka.MultiTopicConsumerUnit
	trackingConsumerUnit   *appkafka.MultiTopicConsumerUnit
	visitProducer          videodomain.VisitEventProducer
}

// NewServiceContext 初始化 video RPC 服务上下文。
func NewServiceContext(c config.Config) *ServiceContext {
	db := dbx.MustOpen(c.DataSource, c.DBPool) // 配好连接池

	// 初始化应用 Redis（Feed 候选池 feed:global）
	rdb := redis.MustNewRedis(c.AppRedis)

	// 初始化阿里云配置
	storage.Init()

	dalRepo, err := NewRepositories(db, rdb)
	logx.Must(err)
	storageAdapter := &StorageAdapter{}

	// Kafka 访问事件生产者：未启用或未配置时留空，RecordVisit 回退到同步处理。
	var visitProducer videodomain.VisitEventProducer
	if c.Kafka.Enable && len(c.Kafka.Brokers) > 0 && c.Kafka.Brokers[0] != "" {
		producer := NewKafkaVideoVisitProducer(c.Kafka.Brokers, c.Kafka.VisitTopic)
		producer.WatchErrors()
		visitProducer = producer
	}

	hotCalculator := newHotScoreCalculator(c.Hot)
	recommendConfig := newRecommendConfig(c.Recommend)
	// 配置里的曝光保留时长和容量
	dalRepo.FeedSeen.SetLimits(c.Recommend.SeenTTL, c.Recommend.SeenMaxSize)
	videoService := videodomain.NewVideoService(dalRepo.Video, dalRepo.VideoStat, dalRepo.VideoQoS, storageAdapter, dalRepo.Feed, dalRepo.FeedSeen, hotCalculator, visitProducer, recommendConfig)
	playbackQoSService := videodomain.NewPlaybackQoSService(dalRepo.PlaybackQoS)

	ctx := &ServiceContext{
		Config:             c,
		DB:                 db,
		Redis:              rdb,
		Dal:                dalRepo,
		VideoService:       videoService,
		PlaybackQoSService: playbackQoSService,
		Storage:            storageAdapter,
		visitProducer:      visitProducer,
	}

	// 启动热度分清理 worker（定时删除过期成员并裁剪规模）。
	if c.Hot.CleanupInterval > 0 && c.Hot.Window > 0 {
		cleanerOpts := []worker.CleanerOption{
			worker.WithCleanupInterval(c.Hot.CleanupInterval),
			worker.WithCleanupWindow(c.Hot.Window),
		}
		if c.Hot.KeepTopN > 0 {
			cleanerOpts = append(cleanerOpts, worker.WithKeepTopN(c.Hot.KeepTopN))
		}
		// 定时按当前时间重算热度分，让没人互动的视频也随时间衰减
		refreshEvery := c.Hot.RefreshInterval
		if refreshEvery <= 0 {
			refreshEvery = 10 * time.Minute
		}
		cleanerOpts = append(cleanerOpts, worker.WithScoreRefresh(videoService, refreshEvery))
		// 多副本时清理和重算各自只让一个副本做；两个任务各用一把锁
		cleanupLock := redis.NewRedisLock(rdb, "lock:worker:hot-cleanup")
		cleanupLock.SetExpire(300)
		refreshLock := redis.NewRedisLock(rdb, "lock:worker:hot-refresh")
		refreshLock.SetExpire(120)
		cleanerOpts = append(cleanerOpts, worker.WithCleanerLocks(cleanupLock, refreshLock))
		ctx.HotScoreCleaner = worker.NewHotScoreCleaner(dalRepo.Feed, cleanerOpts...)
		ctx.HotScoreCleaner.Start(context.Background())
	}

	// 启动 QoS 聚合 worker（按 video_id 聚合 playback_qos_reports 写入 video_qos_stat）。
	if c.QoS.AggregateInterval > 0 && c.QoS.AggregateBatchSize > 0 {
		aggOpts := []worker.AggregatorOption{
			worker.WithAggregateInterval(c.QoS.AggregateInterval),
			worker.WithAggregateBatchSize(c.QoS.AggregateBatchSize),
		}
		if c.QoS.LastIDRedisKey != "" {
			aggOpts = append(aggOpts, worker.WithLastIDRedisKey(c.QoS.LastIDRedisKey))
		}
		if c.QoS.Window > 0 {
			aggOpts = append(aggOpts, worker.WithAggregateWindow(c.QoS.Window))
		}
		if c.QoS.MaxBatchesPerRun > 0 {
			aggOpts = append(aggOpts, worker.WithMaxBatchesPerRun(c.QoS.MaxBatchesPerRun))
		}
		// 多副本时只有一个副本在聚合。锁的过期时间按“一轮最多跑多久”给，宁长勿短
		qosLock := redis.NewRedisLock(rdb, "lock:worker:qos-aggregate")
		qosLock.SetExpire(int(c.QoS.AggregateInterval.Seconds()))
		aggOpts = append(aggOpts, worker.WithAggregatorLocker(qosLock))
		ctx.QoSAggregator = worker.NewQoSAggregator(dalRepo.PlaybackQoS, dalRepo.VideoQoS, rdb, aggOpts...)
		ctx.QoSAggregator.Start(context.Background())
	}

	// Kafka 热度事件消费者：消费热度分重算事件与访问事件。
	if c.Kafka.Enable && len(c.Kafka.Brokers) > 0 && c.Kafka.Brokers[0] != "" {
		ctx.startKafkaConsumer(c, videoService)
		ctx.startTrackingKafkaConsumer(c, videoService)
	}

	return ctx
}

// startKafkaConsumer 启动 Kafka 消费：热度分重算事件 + 访问事件。
func (ctx *ServiceContext) startKafkaConsumer(c config.Config, videoService *videodomain.VideoService) {
	handler := videodomain.NewHotScoreEventHandler(videoService)
	ctx.consumerUnit = newKafkaConsumerUnit(c, handler, "kafka hot-score event consume failed after retries: %v")
	ctx.consumerUnit.Start(context.Background())
}

// startTrackingKafkaConsumer 启动 Kafka 消费：埋点事件。
func (ctx *ServiceContext) startTrackingKafkaConsumer(c config.Config, videoService *videodomain.VideoService) {
	handler := videodomain.NewTrackingEventHandler(ctx.Dal.FeedSeen, ctx.Dal.VideoViewEvent, videoService)

	workerCount := c.Kafka.WorkerCount
	if workerCount <= 0 {
		workerCount = appkafka.DefaultConsumerWorkerCount
	}
	queueSize := c.Kafka.QueueSize
	if queueSize <= 0 {
		queueSize = appkafka.DefaultConsumerQueueSize
	}

	topic := c.Kafka.TrackingTopic
	if topic == "" {
		topic = event.DefaultTrackingTopic
	}

	ctx.trackingConsumerUnit = appkafka.NewMultiTopicConsumerUnitFromConfigs(
		[]appkafka.ConsumerTopicConfig{{Topic: topic}},
		c.Kafka.Brokers,
		c.Kafka.GroupID+"-tracking",
		handler,
		workerCount,
		queueSize,
		appkafka.RetryConfig{
			MaxRetry: 3,
			OnFailure: func(ctx context.Context, msg *appkafka.Event, err error) error {
				logx.Errorf("kafka tracking event consume failed after retries: %v", err)
				return nil
			},
		},
	)
	ctx.trackingConsumerUnit.Start(context.Background())
}

func newKafkaConsumerUnit(c config.Config, handler appkafka.ConsumerHandler, errFormat string) *appkafka.MultiTopicConsumerUnit {
	workerCount := c.Kafka.WorkerCount
	if workerCount <= 0 {
		workerCount = appkafka.DefaultConsumerWorkerCount
	}
	queueSize := c.Kafka.QueueSize
	if queueSize <= 0 {
		queueSize = appkafka.DefaultConsumerQueueSize
	}

	return appkafka.NewMultiTopicConsumerUnitFromConfigs(
		consumerTopics(c),
		c.Kafka.Brokers,
		c.Kafka.GroupID,
		handler,
		workerCount,
		queueSize,
		appkafka.RetryConfig{
			MaxRetry: 3,
			OnFailure: func(ctx context.Context, msg *appkafka.Event, err error) error {
				logx.Errorf(errFormat, err)
				return nil
			},
		},
	)
}

func consumerTopics(c config.Config) []appkafka.ConsumerTopicConfig {
	topics := make([]appkafka.ConsumerTopicConfig, 0, 2)
	if c.Kafka.HotScoreTopic != "" {
		topics = append(topics, appkafka.ConsumerTopicConfig{Topic: c.Kafka.HotScoreTopic})
	}
	if c.Kafka.VisitTopic != "" {
		topics = append(topics, appkafka.ConsumerTopicConfig{Topic: c.Kafka.VisitTopic})
	}
	if len(topics) == 0 {
		topics = []appkafka.ConsumerTopicConfig{
			{Topic: event.DefaultHotScoreRecalcTopic},
			{Topic: event.DefaultVideoVisitTopic},
		}
	}
	// 关注 / 取关事件，用来修正收件箱
	follow := c.Kafka.FollowTopic
	if follow == "" {
		follow = event.DefaultFollowInboxTopic
	}
	return append(topics, appkafka.ConsumerTopicConfig{Topic: follow})
}

const (
	defaultHotBaseScore      = 100
	defaultHotLikeWeight     = 5
	defaultHotCommentWeight  = 10
	defaultHotFavoriteWeight = 3
	defaultHotGravity        = 1.5
)

// newRecommendConfig 根据配置创建推荐策略配置，未配置时使用默认值。
func newRecommendConfig(c config.RecommendConfig) feedpkg.RecommendConfig {
	cfg := feedpkg.DefaultRecommendConfig()
	if c.FetchFactor > 0 {
		cfg.FetchFactor = c.FetchFactor
	}
	if c.MaxAuthorRepeat > 0 {
		cfg.MaxAuthorRepeat = c.MaxAuthorRepeat
	}
	if c.SeenTTL > 0 {
		cfg.SeenTTL = c.SeenTTL
	}
	if c.SeenMaxSize > 0 {
		cfg.SeenMaxSize = c.SeenMaxSize
	}

	weights := cfg.Weights
	if c.HotWeight != 0 {
		weights.HotWeight = c.HotWeight
	}
	if c.RecencyWeight != 0 {
		weights.RecencyWeight = c.RecencyWeight
	}
	if c.FollowWeight != 0 {
		weights.FollowWeight = c.FollowWeight
	}
	if c.QoSWeight != 0 {
		weights.QoSWeight = c.QoSWeight
	}
	cfg.Weights = weights

	return cfg
}

// newHotScoreCalculator 根据配置创建热度分计算器，未配置时使用默认值。
func newHotScoreCalculator(c config.HotConfig) *feedpkg.HotScoreCalculator {
	calc := &feedpkg.HotScoreCalculator{
		BaseScore:      defaultHotBaseScore,
		LikeWeight:     defaultHotLikeWeight,
		CommentWeight:  defaultHotCommentWeight,
		FavoriteWeight: defaultHotFavoriteWeight,
		Gravity:        defaultHotGravity,
	}
	if c.BaseScore != 0 {
		calc.BaseScore = c.BaseScore
	}
	if c.LikeWeight != 0 {
		calc.LikeWeight = c.LikeWeight
	}
	if c.CommentWeight != 0 {
		calc.CommentWeight = c.CommentWeight
	}
	if c.FavoriteWeight != 0 {
		calc.FavoriteWeight = c.FavoriteWeight
	}
	if c.Gravity != 0 {
		calc.Gravity = c.Gravity
	}
	return calc
}

// Close 优雅关闭后台资源。
func (ctx *ServiceContext) Close() {
	// 两个 worker 并行停：go-zero 从收到 SIGTERM 起 5.5 秒就强杀，串行等可能超预算
	var wg sync.WaitGroup
	if ctx.HotScoreCleaner != nil {
		wg.Add(1)
		go func() { defer wg.Done(); ctx.HotScoreCleaner.Stop() }()
	}
	if ctx.QoSAggregator != nil {
		wg.Add(1)
		go func() { defer wg.Done(); ctx.QoSAggregator.Stop() }()
	}
	wg.Wait()
	if ctx.consumerUnit != nil {
		ctx.consumerUnit.Stop()
	}
	if ctx.trackingConsumerUnit != nil {
		ctx.trackingConsumerUnit.Stop()
	}
	if ctx.visitProducer != nil {
		_ = ctx.visitProducer.Close()
	}
}
