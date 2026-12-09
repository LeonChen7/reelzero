package svc

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

type ctxKey string

func TestBackgroundTasksRunAfterRequestEnds(t *testing.T) {
	b := NewBackgroundTasks(2, 10, time.Second)
	defer b.Close()

	reqCtx, cancel := context.WithCancel(context.WithValue(context.Background(), ctxKey("trace"), "abc"))
	done := make(chan error, 1)
	ok := b.Submit(reqCtx, "test", func(ctx context.Context) {
		time.Sleep(20 * time.Millisecond) // 请求已经返回了
		if ctx.Value(ctxKey("trace")) != "abc" {
			done <- context.Canceled
			return
		}
		done <- ctx.Err()
	})
	cancel() // 模拟请求结束，go-zero 会取消请求的 ctx
	if !ok {
		t.Fatal("submit rejected")
	}
	if err := <-done; err != nil {
		t.Fatalf("task saw ctx error %v, or lost request values; it must outlive the request", err)
	}
}

// 队列满了就丢，不阻塞调用方（调用方是正在处理请求的 goroutine）
func TestBackgroundTasksDropWhenFull(t *testing.T) {
	b := NewBackgroundTasks(1, 1, time.Second)
	release := make(chan struct{})
	started := make(chan struct{})
	b.Submit(context.Background(), "blocker", func(context.Context) { close(started); <-release })
	<-started
	if !b.Submit(context.Background(), "queued", func(context.Context) {}) {
		t.Fatal("the queue has room for one task")
	}

	begin := time.Now()
	if b.Submit(context.Background(), "overflow", func(context.Context) {}) {
		t.Fatal("submit should be rejected when the queue is full")
	}
	if time.Since(begin) > 50*time.Millisecond {
		t.Fatal("submit blocked on a full queue")
	}
	close(release)
	b.Close()
}

func TestBackgroundTasksCloseDrainsQueue(t *testing.T) {
	b := NewBackgroundTasks(2, 100, time.Second)
	var n int32
	for i := 0; i < 50; i++ {
		b.Submit(context.Background(), "count", func(context.Context) {
			time.Sleep(time.Millisecond)
			atomic.AddInt32(&n, 1)
		})
	}
	b.Close()
	if got := atomic.LoadInt32(&n); got != 50 {
		t.Fatalf("ran %d of 50 queued tasks before Close returned", got)
	}
	if b.Submit(context.Background(), "late", func(context.Context) {}) {
		t.Fatal("submit after Close must be rejected")
	}
	b.Close() // 重复关闭不 panic
}

func TestBackgroundTasksTimeoutAndPanic(t *testing.T) {
	b := NewBackgroundTasks(1, 10, 30*time.Millisecond)
	defer b.Close()
	got := make(chan error, 1)
	b.Submit(context.Background(), "panics", func(context.Context) { panic("boom") })
	b.Submit(context.Background(), "slow", func(ctx context.Context) {
		<-ctx.Done()
		got <- ctx.Err()
	})
	select {
	case err := <-got:
		if err != context.DeadlineExceeded {
			t.Fatalf("slow task ended with %v, want DeadlineExceeded", err)
		}
	case <-time.After(time.Second):
		t.Fatal("worker died after a panic, or the timeout was not applied")
	}
}
