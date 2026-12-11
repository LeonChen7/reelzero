package svc

import (
	"context"
	"sync"
	"time"

	"go_zero-tiktok/app/gateway/api/internal/xray"

	"github.com/zeromicro/go-zero/core/logx"
)

// BackgroundTasks 执行“请求返回之后再做”的事：固定数量的 worker 加一个有界队列。
//
// 为什么不直接 go func()：每个请求起一个 goroutine 就没有上限，下游一慢，goroutine 和它们持有的内存
// 会跟着请求量无限堆积，最后拖垮网关。这里最多同时跑 workers 个任务，最多排队 queueSize 个，
// 队列满了直接丢弃并记日志：交给它的都是“尽力而为”的事（比如通知），丢一条通知比拖垮网关好。
type BackgroundTasks struct {
	queue   chan backgroundTask
	timeout time.Duration
	wg      sync.WaitGroup

	mu     sync.RWMutex
	closed bool
}

type backgroundTask struct {
	ctx  context.Context
	name string
	fn   func(ctx context.Context)
}

// NewBackgroundTasks workers 个 goroutine 消费一个长度为 queueSize 的队列；每个任务最多执行 timeout。
func NewBackgroundTasks(workers, queueSize int, timeout time.Duration) *BackgroundTasks {
	if workers <= 0 {
		workers = 1
	}
	b := &BackgroundTasks{queue: make(chan backgroundTask, queueSize), timeout: timeout}
	for i := 0; i < workers; i++ {
		b.wg.Add(1)
		go b.run()
	}
	return b
}

// Submit 把任务放进队列，立即返回；队列满了或已经关闭时返回 false，任务不会执行。
//
// 任务拿到的 ctx 由请求的 ctx 派生，但不会随请求结束而取消（context.WithoutCancel）：
// trace 等请求范围的值还在，链路追踪能把后台任务挂在原请求下面；超时由 BackgroundTasks 自己控制。
func (b *BackgroundTasks) Submit(ctx context.Context, name string, fn func(ctx context.Context)) bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.closed {
		return false
	}
	select {
	case b.queue <- backgroundTask{ctx: context.WithoutCancel(ctx), name: name, fn: fn}:
		return true
	default:
		// 只记日志的话，压测时丢了成千上万条通知也只是日志里多几行
		xray.BackgroundDropped.Inc(name)
		logx.WithContext(ctx).Errorf("background queue full, dropped task %q", name)
		return false
	}
}

func (b *BackgroundTasks) run() {
	defer b.wg.Done()
	// 队列关闭后，range 会先把剩下的任务取完再退出
	for t := range b.queue {
		b.exec(t)
	}
}

func (b *BackgroundTasks) exec(t backgroundTask) {
	ctx, cancel := context.WithTimeout(t.ctx, b.timeout)
	defer cancel()
	defer func() {
		if r := recover(); r != nil {
			logx.WithContext(ctx).Errorf("background task %q panicked: %v", t.name, r)
		}
	}()
	t.fn(ctx)
}

// Close 不再接收新任务，等队列里已有的任务执行完再返回。可以重复调用。
func (b *BackgroundTasks) Close() {
	b.mu.Lock()
	if !b.closed {
		b.closed = true
		// 在写锁里关闭：Submit 持有读锁时不可能有人关闭通道，所以不会出现向已关闭通道发送导致的 panic
		close(b.queue)
	}
	b.mu.Unlock()
	b.wg.Wait()
}
