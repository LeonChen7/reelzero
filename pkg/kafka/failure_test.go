package kafka

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeDLQ struct {
	err  error
	sent []*Event
}

func (f *fakeDLQ) SendMessage(_ context.Context, e *Event) error {
	f.sent = append(f.sent, e)
	return f.err
}

func recordOutcomes(t *testing.T) *[]string {
	t.Helper()
	var mu sync.Mutex
	got := []string{}
	old := observeFailure
	observeFailure = func(topic, outcome string) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, topic+":"+outcome)
	}
	t.Cleanup(func() { observeFailure = old })
	return &got
}

func alwaysFail() ConsumerHandler {
	return ConsumerHandlerFunc(func(context.Context, *Event) error { return errors.New("downstream down") })
}

// 重试耗尽之后消息去了哪里，必须能从指标上看出来：进了死信、被兜底处理、还是直接丢了。
func TestRetryConsumerReportsWhereFailedMessagesGo(t *testing.T) {
	noWait := func(int) time.Duration { return 0 }
	msg := func() *Event { return &Event{Type: "VideoVisit", Msg: &Message{Topic: "video-visit-events"}} }

	tests := []struct {
		name string
		cfg  RetryConfig
		want string
	}{
		{"no dlq configured", RetryConfig{MaxRetry: 1, Backoff: noWait}, "video-visit-events:dropped"},
		{"dlq ok", RetryConfig{MaxRetry: 1, Backoff: noWait, DLQProducer: &fakeDLQ{}, DLQTopic: "video.dlq"}, "video-visit-events:dlq"},
		{"dlq write fails", RetryConfig{MaxRetry: 1, Backoff: noWait, DLQProducer: &fakeDLQ{err: errors.New("broker gone")}, DLQTopic: "video.dlq"}, "video-visit-events:dropped"},
		{"fallback ok", RetryConfig{MaxRetry: 1, Backoff: noWait, OnFailure: func(context.Context, *Event, error) error { return nil }}, "video-visit-events:fallback"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := recordOutcomes(t)
			if err := NewRetryConsumer(alwaysFail(), tt.cfg).Consume(context.Background(), msg()); err != nil {
				t.Fatalf("Consume = %v, want nil so the offset moves on", err)
			}
			if len(*got) != 1 || (*got)[0] != tt.want {
				t.Fatalf("outcomes = %v, want [%s]", *got, tt.want)
			}
		})
	}
}

// 停机时 ctx 被取消，重试的等待要立刻结束；消息既不进死信也不算处理完，留给重启后重投。
func TestRetryConsumerStopsWaitingWhenCanceled(t *testing.T) {
	got := recordOutcomes(t)
	dlq := &fakeDLQ{}
	rc := NewRetryConsumer(alwaysFail(), RetryConfig{
		MaxRetry: 3, Backoff: func(int) time.Duration { return 10 * time.Second },
		DLQProducer: dlq, DLQTopic: "video.dlq",
	})
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)

	start := time.Now()
	err := rc.Consume(ctx, &Event{Msg: &Message{Topic: "t"}})
	if took := time.Since(start); took > time.Second {
		t.Fatalf("Consume kept sleeping %v after cancel", took)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Consume = %v, want context.Canceled so the offset is not committed", err)
	}
	if len(dlq.sent) != 0 || len(*got) != 0 {
		t.Fatalf("canceled message went to dlq=%d outcomes=%v", len(dlq.sent), *got)
	}
}

// 下游挂了、队列里还压着消息时，StopAndWait 不能一条条重试到被强杀：宽限期一到就取消正在处理的消息。
func TestWorkerPoolStopIsBounded(t *testing.T) {
	old := poolStopGrace
	poolStopGrace = 100 * time.Millisecond
	t.Cleanup(func() { poolStopGrace = old })

	var commits int32
	handler := ConsumerHandlerFunc(func(ctx context.Context, e *Event) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
			return nil
		}
	})
	pool := NewWorkerPool(1, 16, handler)
	pool.Start(context.Background())
	for i := 0; i < 5; i++ {
		pool.Submit(&Event{Msg: &Message{Key: []byte("k")}}, func() { atomic.AddInt32(&commits, 1) })
	}

	start := time.Now()
	pool.StopAndWait()
	if took := time.Since(start); took > time.Second {
		t.Fatalf("StopAndWait took %v", took)
	}
	if n := atomic.LoadInt32(&commits); n != 0 {
		t.Fatalf("committed %d canceled messages, want 0 (they must be redelivered)", n)
	}
}

// 消费延迟 = 分区最新位置 - 已提交位置。卡住时（不再提交）延迟要随新消息增长，而不是停在旧值。
func TestLagTracker(t *testing.T) {
	var lt lagTracker
	got := map[int]int64{}
	lt.set = func(_ string, partition int, lag int64) { got[partition] = lag }

	lt.fetched("t", 0, 10, 100) // 拿到 offset 10，分区里已有 100 条（下一条是 100）
	if got[0] != 90 {
		t.Fatalf("lag before any commit = %d, want 90", got[0])
	}
	lt.committed("t", 0, 49) // 0..49 处理完
	if got[0] != 50 {
		t.Fatalf("lag after commit = %d, want 50", got[0])
	}
	lt.fetched("t", 0, 60, 200) // 没有新的提交，分区涨到 200
	if got[0] != 150 {
		t.Fatalf("lag while stuck = %d, want 150", got[0])
	}
	lt.fetched("t", 1, 0, 5)
	if got[1] != 5 || got[0] != 150 {
		t.Fatalf("partitions mixed up: %v", got)
	}
}
