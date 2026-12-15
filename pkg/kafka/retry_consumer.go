package kafka

import (
	"context"
	"fmt"
	"runtime/debug"
	"time"

	appLogger "go_zero-tiktok/pkg/logger"
)

// RetryConfig 消费重试配置
type RetryConfig struct {
	MaxRetry    int
	Backoff     func(retry int) time.Duration // 可选，为空时使用指数退避
	DLQProducer DLQWriter                     // 可选，死信队列生产者；只给 DLQTopic 时由消费单元自己创建
	DLQTopic    string                        // 可选，死信 topic

	// OnFailure 消费重试耗尽后的失败回调（降级兜底）。
	// 典型用途：异步落库失败后降级为同步落库（如直接写 MySQL），避免事件丢失。
	// 返回 nil 表示降级成功，该消息视为已处理，正常提交 offset；
	// 返回 error 表示降级也失败，随后仍走 DLQ（若配置）并跳过该消息。
	OnFailure func(ctx context.Context, msg *Event, err error) error
}

// DLQWriter 写死信的生产者，*Producer 满足这个接口。
type DLQWriter interface {
	SendMessage(ctx context.Context, m *Event) error
}

// RetryConsumer 对 ConsumerHandler 包装有限次重试，超过后优先触发 OnFailure 失败回调
// 做降级兜底（如降级同步落库），回调仍失败则写入死信队列并返回 nil。
// 返回 nil 是为了让上层正常提交 offset，避免单条 poison message 阻塞整个消费进度
type RetryConsumer struct {
	handler ConsumerHandler
	cfg     RetryConfig
}

func NewRetryConsumer(handler ConsumerHandler, cfg RetryConfig) *RetryConsumer {
	if cfg.MaxRetry <= 0 {
		cfg.MaxRetry = 3
	}
	if cfg.Backoff == nil {
		cfg.Backoff = defaultBackoff
	}
	return &RetryConsumer{
		handler: handler,
		cfg:     cfg,
	}
}

func (c *RetryConsumer) Consume(ctx context.Context, msg *Event) error {
	var lastErr error
	for i := 0; i <= c.cfg.MaxRetry; i++ {
		err := c.safeConsume(ctx, msg)
		if err == nil {
			return nil
		}
		lastErr = err
		if ctx.Err() != nil {
			// 停机取消：不算失败，不进死信，也不提交 offset，重启后重投
			return ctx.Err()
		}
		appLogger.Warnf("consume failed, retry=%d, error=%v", i, err)
		if i < c.cfg.MaxRetry {
			t := time.NewTimer(c.cfg.Backoff(i))
			select {
			case <-ctx.Done():
				t.Stop()
				return ctx.Err()
			case <-t.C:
			}
		}
	}
	topic := topicOf(msg)
	// 重试耗尽：优先触发失败回调做降级兜底（如降级同步落库）。
	// 回调成功视为已处理（正常提交 offset）；回调失败才丢弃/写 DLQ。
	if c.cfg.OnFailure != nil {
		if fallbackErr := c.cfg.OnFailure(ctx, msg, lastErr); fallbackErr == nil {
			appLogger.Warnf("consume failed after %d retries, onFailure fallback succeeded, message treated as handled: %v", c.cfg.MaxRetry, lastErr)
			observeFailure(topic, "fallback")
			return nil
		} else {
			lastErr = fallbackErr
			appLogger.Errorf("onFailure fallback failed: %v", fallbackErr)
		}
	}
	if c.sendToDLQ(ctx, msg, lastErr) {
		appLogger.Errorf("consume failed after %d retries, sent to %s: %v", c.cfg.MaxRetry, c.cfg.DLQTopic, lastErr)
		observeFailure(topic, "dlq")
		return nil
	}
	// 没有死信或者死信也写不进去：只能跳过，否则这条消息会卡住整个分片
	appLogger.Errorf("consume failed after %d retries, message dropped: topic=%s type=%s err=%v", c.cfg.MaxRetry, topic, typeOf(msg), lastErr)
	observeFailure(topic, "dropped")
	return nil
}

func topicOf(msg *Event) string {
	if msg == nil || msg.Msg == nil {
		return ""
	}
	return msg.Msg.Topic
}

func typeOf(msg *Event) string {
	if msg == nil {
		return ""
	}
	return msg.Type
}

// safeConsume 把底层 handler 的 panic 转成 error（带堆栈），纳入重试流程，
// 避免 panic 逃逸导致调用方（如 worker goroutine）死亡。
func (c *RetryConsumer) safeConsume(ctx context.Context, msg *Event) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("handler panic: %v\n%s", r, debug.Stack())
		}
	}()
	return c.handler.Consume(ctx, msg)
}

// sendToDLQ 写死信，返回是否写成功。
func (c *RetryConsumer) sendToDLQ(ctx context.Context, msg *Event, err error) bool {
	if c.cfg.DLQProducer == nil || c.cfg.DLQTopic == "" {
		return false
	}
	var key []byte
	if msg != nil && msg.Msg != nil {
		key = msg.Msg.Key
	}
	dlqMsg := &Event{
		Type: "DeadLetter",
		Data: map[string]interface{}{
			"original": msg,
			"error":    err.Error(),
			"time":     time.Now().UnixMilli(),
		},
		Msg: &Message{Topic: c.cfg.DLQTopic, Key: key},
	}
	if sendErr := c.cfg.DLQProducer.SendMessage(ctx, dlqMsg); sendErr != nil {
		appLogger.Errorf("send to dlq %s failed: %v", c.cfg.DLQTopic, sendErr)
		return false
	}
	return true
}

func defaultBackoff(retry int) time.Duration {
	// 1s, 2s, 4s...
	d := time.Duration(1<<retry) * time.Second
	if d > 30*time.Second {
		return 30 * time.Second
	}
	return d
}
