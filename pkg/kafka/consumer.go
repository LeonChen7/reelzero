package kafka

import (
	"context"
	"encoding/json"
	"fmt"

	"go_zero-tiktok/pkg/xerr"

	kafkaGo "github.com/segmentio/kafka-go"
)

// DecodeError 消息取到了，但 Value 不是合法的事件 JSON（poison message）。
// Msg 只带位置信息（topic / partition / offset / key），没有内容。
type DecodeError struct {
	Msg *Message
	Err error
}

func (e *DecodeError) Error() string {
	return fmt.Sprintf("decode kafka message topic=%s partition=%d offset=%d: %v", e.Msg.Topic, e.Msg.Partition, e.Msg.Offset, e.Err)
}

func (e *DecodeError) Unwrap() error { return e.Err }

type KafkaReader struct {
	r   *kafkaGo.Reader
	lag *lagTracker // 只有消费组模式才有“已提交位置”，才算延迟
}

func NewReader(r *kafkaGo.Reader) *KafkaReader {
	k := &KafkaReader{r: r}
	if group := r.Config().GroupID; group != "" {
		k.lag = newLagTracker(group)
	}
	return k
}

// NewGroupReader 创建消费者组模式的 Reader，业务侧优先使用这个。
// CommitInterval 固定为 0（同步提交），确保 offset 提交节奏完全由 commitCoordinator 控制。
func NewGroupReader(brokers []string, topic, groupID string) *KafkaReader {
	r := kafkaGo.NewReader(kafkaGo.ReaderConfig{
		Brokers:        brokers,
		Topic:          topic,
		GroupID:        groupID,
		MinBytes:       readerMinBytes,
		MaxBytes:       readerMaxBytes,
		CommitInterval: 0,
	})
	return NewReader(r)
}

// NewKafkaReader 创建指定 topic+groupID 的 Reader
func (m *MyKafa) NewKafkaReader(ctx context.Context, brokers []string, topic string, groupID string) *KafkaReader {
	r := kafkaGo.NewReader(kafkaGo.ReaderConfig{
		Brokers:  brokers,
		Topic:    topic,
		GroupID:  groupID,
		MinBytes: 10e3,
		MaxBytes: 10e6,
	})
	return NewReader(r)
}

func (k *KafkaReader) Fetch(ctx context.Context) (*Event, error) {
	m, err := k.r.FetchMessage(ctx)
	if err != nil {
		return nil, xerr.Wrap(err, "KafkaReader.Fetch.FetchMessage")
	}
	if k.lag != nil {
		k.lag.fetched(m.Topic, m.Partition, m.Offset, m.HighWaterMark)
	}

	var event Event
	if err := json.Unmarshal(m.Value, &event); err != nil {
		// 带上消息的位置返回：调用方需要知道是哪个 offset 坏了，才能跳过它并继续提交
		return nil, &DecodeError{
			Msg: &Message{Topic: m.Topic, Partition: m.Partition, Offset: m.Offset, Key: m.Key},
			Err: err,
		}
	}

	if event.Msg == nil {
		event.Msg = &Message{}
	}
	event.Msg.Topic = m.Topic
	event.Msg.Partition = m.Partition
	event.Msg.Offset = m.Offset
	event.Msg.Key = m.Key
	event.Msg.Trace = extractTraceHeaders(m.Headers)
	return &event, nil
}

func (k *KafkaReader) Commit(ctx context.Context, msg *Message) error {
	if msg == nil {
		return nil
	}

	if err := k.r.CommitMessages(ctx, kafkaGo.Message{
		Topic:     msg.Topic,
		Partition: msg.Partition,
		Offset:    msg.Offset,
	}); err != nil {
		return xerr.Wrap(err, "KafkaReader.Commit.CommitMessages")
	}
	if k.lag != nil {
		k.lag.committed(msg.Topic, msg.Partition, msg.Offset)
	}
	return nil
}

// Close 关闭底层 Reader
func (k *KafkaReader) Close() error {
	return k.r.Close()
}

func (k *KafkaReader) UnmarshalMessage(m *Message) (*Event, error) {
	var event Event
	err := json.Unmarshal(m.Value, &event)
	if err != nil {
		return nil, xerr.Wrap(err, "KafkaReader.UnmarshalMessage")
	}
	return &event, nil
}
