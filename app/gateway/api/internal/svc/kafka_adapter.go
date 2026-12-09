package svc

import (
	"context"
	"time"

	"go_zero-tiktok/app/gateway/api/internal/types"
	"go_zero-tiktok/pkg/event"
	"go_zero-tiktok/pkg/kafka"
	appLogger "go_zero-tiktok/pkg/logger"
)

// HotScoreRecalcProducer 热度分重算事件生产者接口。
// Gateway 通过该接口解耦与 video.rpc 的直接调用。
type HotScoreRecalcProducer interface {
	Send(ctx context.Context, videoID int64) error
	Close() error
}

// kafkaHotScoreRecalcProducer Kafka 实现的热度分重算事件生产者。
type kafkaHotScoreRecalcProducer struct {
	producer *kafka.Producer
	topic    string
}

// NewKafkaHotScoreRecalcProducer 创建 Kafka 热度分重算事件生产者。
func NewKafkaHotScoreRecalcProducer(brokers []string, topic string) *kafkaHotScoreRecalcProducer {
	if topic == "" {
		topic = event.DefaultHotScoreRecalcTopic
	}
	return &kafkaHotScoreRecalcProducer{
		producer: kafka.NewProducer(brokers, topic),
		topic:    topic,
	}
}

// WatchErrors 启动后台 goroutine 监听异步发送失败。
// 仅当 Producer 为 Async=true 模式时才有意义；失败仅做日志+告警。
func (p *kafkaHotScoreRecalcProducer) WatchErrors() {
	go func() {
		for err := range p.producer.Errors() {
			appLogger.Errorf("Kafka 热度分重算事件发送失败: %v", err)
			// TODO: 接入 Prometheus 指标 hot_score_producer_error_total
		}
	}()
}

func (p *kafkaHotScoreRecalcProducer) Send(ctx context.Context, videoID int64) error {
	if videoID == 0 {
		return nil
	}
	return p.producer.SendMessage(ctx, event.HotScoreRecalcEvent{VideoID: videoID}.ToKafkaEvent(p.topic))
}

func (p *kafkaHotScoreRecalcProducer) Close() error {
	return p.producer.Close()
}

// FollowInboxProducer 关注 / 取关事件生产者（s08）。
type FollowInboxProducer interface {
	Send(ctx context.Context, userID, authorID int64, follow bool) error
	Close() error
}

type kafkaFollowInboxProducer struct {
	producer *kafka.Producer
	topic    string
}

// NewKafkaFollowInboxProducer 创建关注事件生产者。
func NewKafkaFollowInboxProducer(brokers []string, topic string) *kafkaFollowInboxProducer {
	if topic == "" {
		topic = event.DefaultFollowInboxTopic
	}
	return &kafkaFollowInboxProducer{producer: kafka.NewProducer(brokers, topic), topic: topic}
}

// WatchErrors 记录异步发送失败（s07 接上了 Completion，这里才收得到）。
func (p *kafkaFollowInboxProducer) WatchErrors() {
	go func() {
		for err := range p.producer.Errors() {
			appLogger.Errorf("Kafka 关注事件发送失败: %v", err)
		}
	}()
}

func (p *kafkaFollowInboxProducer) Send(ctx context.Context, userID, authorID int64, follow bool) error {
	e := event.FollowInboxEvent{UserID: userID, AuthorID: authorID, Follow: follow}
	return p.producer.SendMessage(ctx, e.ToKafkaEvent(p.topic))
}

func (p *kafkaFollowInboxProducer) Close() error {
	return p.producer.Close()
}

// TrackingEventProducer 埋点事件生产者接口。
type TrackingEventProducer interface {
	SendBatch(ctx context.Context, userID int64, events []types.TrackingEventRequest) error
	Close() error
}

// kafkaTrackingEventProducer Kafka 实现的埋点事件生产者。
type kafkaTrackingEventProducer struct {
	producer *kafka.Producer
	topic    string
}

// noopTrackingEventProducer Kafka 没启用时的空实现：埋点直接丢弃。
type noopTrackingEventProducer struct{}

func (noopTrackingEventProducer) SendBatch(context.Context, int64, []types.TrackingEventRequest) error {
	return nil
}
func (noopTrackingEventProducer) Close() error { return nil }

// NewKafkaTrackingEventProducer 创建 Kafka 埋点事件生产者。
func NewKafkaTrackingEventProducer(brokers []string, topic string) *kafkaTrackingEventProducer {
	if topic == "" {
		topic = event.DefaultTrackingTopic
	}
	return &kafkaTrackingEventProducer{
		producer: kafka.NewProducer(brokers, topic),
		topic:    topic,
	}
}

// WatchErrors 启动后台 goroutine 监听异步发送失败。
func (p *kafkaTrackingEventProducer) WatchErrors() {
	go func() {
		for err := range p.producer.Errors() {
			appLogger.Errorf("Kafka 埋点事件发送失败: %v", err)
		}
	}()
}

func (p *kafkaTrackingEventProducer) SendBatch(ctx context.Context, userID int64, events []types.TrackingEventRequest) error {
	// 直接在请求的 goroutine 里发，一批事件一次 WriteMessages（s07）。
	// Producer 是异步模式，正常情况下这一步只是放进 kafka-go 的缓冲，微秒级返回；
	// 只有元数据缓存过期又连不上 broker 时才会等，这里最多等 trackingSendTimeout，然后丢弃这批埋点。
	// 修复前每个请求另起一个 goroutine 逐条发：goroutine 没有上限，broker 不可用时会一直堆积。
	// 真正发往 broker 的结果通过 Completion 进 Errors()，由 WatchErrors 记录。
	batch := make([]*kafka.Event, 0, len(events))
	for _, ev := range events {
		if kafkaEvent := buildTrackingKafkaEvent(userID, ev, p.topic); kafkaEvent != nil {
			batch = append(batch, kafkaEvent)
		}
	}
	sendCtx, cancel := context.WithTimeout(ctx, trackingSendTimeout)
	defer cancel()
	if err := p.producer.SendMessages(sendCtx, batch...); err != nil {
		appLogger.Errorf("Kafka 埋点事件发送失败 topic=%s user=%d n=%d err=%v", p.topic, userID, len(batch), err)
	}
	return nil
}

// trackingSendTimeout 埋点是尽力而为的数据，不值得让请求为它多等
const trackingSendTimeout = 500 * time.Millisecond

func (p *kafkaTrackingEventProducer) Close() error {
	// kafka-go 的 Close 会先把缓冲里的消息发完
	return p.producer.Close()
}

// normalizeEventType 把前端可能使用的各种 event_type 写法统一映射到 event 包常量。
// 对外 API 约定为小写（impression / play / ...），但旧客户端或测试可能传大写驼峰，这里做兼容。
func normalizeEventType(t string) string {
	switch t {
	case "impression", "Impression", "VideoImpression":
		return event.ImpressionType
	case "play", "Play", "VideoPlay":
		return event.PlayType
	case "progress", "Progress", "VideoProgress":
		return event.ProgressType
	case "complete", "Complete", "VideoComplete":
		return event.CompleteType
	case "comment", "Comment", "VideoComment":
		return event.CommentType
	case "follow", "Follow", "UserFollow":
		return event.FollowType
	case "share", "Share", "VideoShare":
		return event.ShareType
	default:
		return t
	}
}

// buildTrackingKafkaEvent 把 Gateway 请求转换为 kafka.Event。
func buildTrackingKafkaEvent(userID int64, req types.TrackingEventRequest, topic string) *kafka.Event {
	base := event.TrackingEventBase{
		Timestamp: req.Timestamp,
		UserID:    userID,
		DeviceID:  "", // Gateway 暂不采集 device_id
		ClientIP:  "",
	}
	if base.Timestamp == 0 {
		base.Timestamp = time.Now().UnixMilli()
	}

	switch normalizeEventType(req.EventType) {
	case event.ImpressionType:
		return event.ImpressionEvent{
			TrackingEventBase: base,
			VideoID:           req.VideoID,
			Scene:             req.Scene,
			RequestID:         req.RequestID,
			Position:          req.Position,
		}.ToKafkaEvent(topic)
	case event.PlayType:
		return event.PlayEvent{
			TrackingEventBase: base,
			VideoID:           req.VideoID,
			Scene:             req.Scene,
			RequestID:         req.RequestID,
			DurationMs:        req.DurationMs,
		}.ToKafkaEvent(topic)
	case event.ProgressType:
		return event.ProgressEvent{
			TrackingEventBase: base,
			VideoID:           req.VideoID,
			ProgressPct:       req.Progress,
			WatchMs:           req.WatchMs,
			DurationMs:        req.DurationMs,
		}.ToKafkaEvent(topic)
	case event.CompleteType:
		return event.CompleteEvent{
			TrackingEventBase: base,
			VideoID:           req.VideoID,
			WatchMs:           req.WatchMs,
			DurationMs:        req.DurationMs,
		}.ToKafkaEvent(topic)
	case event.CommentType:
		return event.CommentEvent{
			TrackingEventBase: base,
			VideoID:           req.VideoID,
			CommentID:         req.CommentID,
		}.ToKafkaEvent(topic)
	case event.FollowType:
		return event.FollowEvent{
			TrackingEventBase: base,
			TargetUserID:      req.FollowUserID,
			Action:            req.Action,
		}.ToKafkaEvent(topic)
	case event.ShareType:
		return event.ShareEvent{
			TrackingEventBase: base,
			VideoID:           req.VideoID,
			Channel:           req.Channel,
		}.ToKafkaEvent(topic)
	default:
		return nil
	}
}
