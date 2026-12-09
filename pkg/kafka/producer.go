package kafka

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	appLogger "go_zero-tiktok/pkg/logger"
	"go_zero-tiktok/pkg/xerr"

	"github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	oteltrace "go.opentelemetry.io/otel/trace"
)

// producerErrQueueSize 异步写失败错误通道缓冲大小。
// kafka-go 通过 Completion 回调上报异步写结果，本封装把失败错误收集进该通道，
// 避免回调阻塞 writer 内部 goroutine。
const producerErrQueueSize = 64

type Producer struct {
	writer *kafka.Writer
	errCh  chan error
}

// ProducerConfig Producer 配置，业务可按场景选择同步/异步、Ack 级别
type ProducerConfig struct {
	Brokers      []string
	Topic        string
	Async        bool
	RequiredAcks int
	BatchSize    int
	BatchBytes   int
	BatchTimeout time.Duration
	WriteTimeout time.Duration
	ReadTimeout  time.Duration
	// Balancer 分区路由策略，决定消息进入哪个分区。
	// 业务需要"按 key 保证有序"（如点赞按 target_id 分区）时必须使用按 key 哈希的 Balancer：
	//   - &kafka.Hash{}：基于 FNV-1a 哈希，同 key 必进同一分区；key 为 nil 时退化为轮询。
	//   - &kafka.Murmur2Balancer{}：与 Java 客户端默认分区器一致。
	// 注意：&kafka.LeastBytes{}（旧默认）只按分区累计字节数做负载均衡、不按 key 哈希，
	// 同 key 消息不保证进同一分区，"按 target_id 保证有序"会失效。
	// 为空时默认使用 &kafka.Hash{}。
	Balancer kafka.Balancer
}

// NewProducerWithConfig 根据配置创建 Producer
func NewProducerWithConfig(cfg ProducerConfig) *Producer {
	if cfg.RequiredAcks == 0 {
		cfg.RequiredAcks = int(kafka.RequireOne)
	}
	if cfg.BatchSize == 0 {
		cfg.BatchSize = producerBatchSize
	}
	if cfg.BatchBytes == 0 {
		cfg.BatchBytes = producerBatchBytes
	}
	if cfg.BatchTimeout == 0 {
		cfg.BatchTimeout = producerBatchTimeout
	}
	if cfg.WriteTimeout == 0 {
		cfg.WriteTimeout = producerWriteTimeout
	}
	if cfg.ReadTimeout == 0 {
		cfg.ReadTimeout = producerReadTimeout
	}

	balancer := cfg.Balancer
	if balancer == nil {
		// 默认按 key 哈希分区：同 key（如点赞的 target_id）必进同一分区，保证单 target 有序。
		balancer = &kafka.Hash{}
	}

	// 说明：本封装按 cfg.Async 决定是否异步写；由调用方根据场景选择。
	// 异步模式下 WriteMessages 只把消息放进缓冲就返回，不会因为 broker 慢而阻塞调用方，
	// 所以调用方不需要再自己开 goroutine 发送（s07）。
	errCh := make(chan error, producerErrQueueSize)

	p := &Producer{errCh: errCh}
	p.writer = &kafka.Writer{
		Addr:         kafka.TCP(cfg.Brokers...),
		Topic:        cfg.Topic,
		Balancer:     balancer,
		WriteTimeout: cfg.WriteTimeout,
		ReadTimeout:  cfg.ReadTimeout,
		RequiredAcks: kafka.RequiredAcks(cfg.RequiredAcks),
		Async:        cfg.Async,
		BatchSize:    cfg.BatchSize,
		BatchBytes:   int64(cfg.BatchBytes),
		BatchTimeout: cfg.BatchTimeout,
		ErrorLogger:  kafka.LoggerFunc(func(format string, a ...interface{}) { appLogger.Errorf("[kafka] write error: "+format, a...) }),
		// 异步模式下 WriteMessages 只是放进缓冲，真正的发送结果只能从 Completion 拿到。
		// 修复前没设 Completion，Errors() 通道永远是空的，几处 WatchErrors 一直收不到任何错误（s07）。
		Completion: p.onCompletion,
	}
	return p
}

// onCompletion 由 kafka-go 的后台 goroutine 调用；不能阻塞它，通道满了就丢弃并打日志。
func (k *Producer) onCompletion(msgs []kafka.Message, err error) {
	if err == nil {
		return
	}
	failed := fmt.Errorf("deliver %d message(s) to %s: %w", len(msgs), k.writer.Topic, err)
	select {
	case k.errCh <- failed:
	default:
		appLogger.Errorf("kafka error channel full, dropping: %v", failed)
	}
}

// NewProducer 创建 Kafka Producer（异步模式，批量发送）
// 保留旧接口兼容，新业务优先使用 NewProducerWithConfig
func NewProducer(brokers []string, topic string) *Producer {
	return NewProducerWithConfig(ProducerConfig{
		Brokers:      brokers,
		Topic:        topic,
		Async:        true,
		RequiredAcks: int(kafka.RequireOne),
	})
}

func (k *Producer) SendMessage(ctx context.Context, m *Event) error {
	return k.SendMessages(ctx, m)
}

// SendMessages 一次 WriteMessages 写多条消息（s07）。
//
// 异步模式下 WriteMessages 把消息放进缓冲就返回，但放之前要知道 topic 有几个分区：
// kafka-go 会查一次元数据（默认缓存 6 秒）。缓存过期又连不上 broker 时，这一步会一直等到 ctx 结束
// 或拨号超时（默认 3 秒）。逐条调用 SendMessage 发 100 个埋点，最坏要等 100 次；合成一次调用只等一次。
func (k *Producer) SendMessages(ctx context.Context, events ...*Event) error {
	if len(events) == 0 {
		return nil
	}

	// A producer span, plus the trace context in the message headers, so the
	// consumer's work shows up in the same trace as the request that caused it.
	ctx, span := tracer.Start(ctx, "kafka.produce "+k.writer.Topic,
		oteltrace.WithSpanKind(oteltrace.SpanKindProducer),
		oteltrace.WithAttributes(attribute.String("messaging.system", "kafka"),
			attribute.String("messaging.destination.name", k.writer.Topic),
			attribute.Int("messaging.batch.message_count", len(events))))
	defer span.End()

	msgs := make([]kafka.Message, 0, len(events))
	for _, m := range events {
		payload, err := k.MarshalMessage(m)
		if err != nil {
			span.RecordError(err)
			return xerr.Wrap(err, "Producer.SendMessage.Marshal")
		}
		msgs = append(msgs, kafka.Message{
			Key:     m.Msg.Key,
			Value:   payload,
			Headers: injectTraceHeaders(ctx),
		})
	}

	err := k.writer.WriteMessages(ctx, msgs...)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		// 异步模式下这里的错误只来自“放进缓冲之前”：元数据查询失败、消息过大、Writer 已关闭。
		// 真正发往 broker 的失败走 Completion → Errors()。
		appLogger.Errorf("Kafka WriteMessages 失败 topic=%s n=%d err=%v", k.writer.Topic, len(msgs), err)
		return xerr.Wrap(err, "Producer.SendMessage.WriteMessages")
	}
	return nil
}

// Errors 返回异步写失败通道。
// 仅当 Async=true 时写失败才会进入该通道；调用方必须后台 goroutine 消费，
// 否则失败无法感知（或通道满时错误被丢弃并记日志）。Close 后通道被关闭，range 自动退出。
func (k *Producer) Errors() <-chan error {
	return k.errCh
}

// Close 关闭 Producer：先把缓冲里的消息发完（kafka-go 的 Close 会等所有 Completion 回调返回），
// 再关闭错误通道，WatchErrors 里的 range 随之退出。顺序不能反：先关通道，回调再往里写会 panic。
func (k *Producer) Close() error {
	err := k.writer.Close()
	close(k.errCh)
	return err
}

// MarshalMessage 将整个 event 结构体序列化为 []byte（作为 Kafka 的 Value）
func (k *Producer) MarshalMessage(m *Event) ([]byte, error) {
	payload, err := json.Marshal(m)
	if err != nil {
		return nil, xerr.Wrap(err, "Producer.MarshalMessage")
	}
	return payload, nil
}
