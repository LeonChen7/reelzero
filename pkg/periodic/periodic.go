// Package periodic 后台定时任务的通用循环。
//
// Runner 负责几件每个定时任务都要做对的事：
//   - Stop 会等正在执行的那一轮跑完（超过宽限期就取消它的 ctx），不让进程退出时把它拦腰截断；
//   - 恢复执行函数里的 panic：goroutine 里没被 recover 的 panic 会让整个进程退出；
//   - 配置了 Locker 时只有拿到锁的副本才执行这一轮，多副本部署时不会每个副本各跑一遍。
package periodic

import (
	"context"
	"fmt"
	"runtime/debug"
	"sync"
	"time"

	appLogger "go_zero-tiktok/pkg/logger"

	"github.com/zeromicro/go-zero/core/metric"
)

// 每个定时任务的指标：“这个任务还在不在正常跑”只看日志是看不出来的，要有指标才能画图、才能告警。
var (
	runsTotal = metric.NewCounterVec(&metric.CounterVecOpts{
		Namespace: "reelzero", Subsystem: "worker", Name: "runs_total",
		Help:   "Periodic job rounds by outcome: ok, error, panic, canceled, skipped (another replica holds the lock), lock_error.",
		Labels: []string{"name", "outcome"},
	})
	lastSuccess = metric.NewGaugeVec(&metric.GaugeVecOpts{
		Namespace: "reelzero", Subsystem: "worker", Name: "last_success_seconds",
		Help:   "Unix time of the job's most recent successful round on this replica.",
		Labels: []string{"name"},
	})
	intervalSeconds = metric.NewGaugeVec(&metric.GaugeVecOpts{
		Namespace: "reelzero", Subsystem: "worker", Name: "interval_seconds",
		Help:   "How often the job is scheduled to run.",
		Labels: []string{"name"},
	})
)

// observe 记录一轮的结果。测试里替换它来断言结果。
var observe = func(name, outcome string) {
	runsTotal.Inc(name, outcome)
	if outcome == "ok" {
		lastSuccess.Set(float64(time.Now().Unix()), name)
	}
}

// DefaultStopGrace 各个 worker 的 Stop 用的宽限期：等 1 秒，再取消，最多再等 1 秒。
//
// 为什么这么短：go-zero 收到 SIGTERM 后，1 秒（WrapUpTime）后开始优雅关闭 gRPC 服务，
// 从收到信号算起 5.5 秒（WaitTime）还没退出，就自己给自己再发一次信号强杀。
// main 里的 defer（停 worker、关 Kafka 生产者）都得挤在这 5.5 秒里，所以每个 worker 最多占 2 秒，
// 而且 svc 的 Close 里多个 worker 要并行停。真要更长，在配置里加大 Shutdown.WaitTime。
const DefaultStopGrace = time.Second

// Locker 分布式锁，go-zero 的 *redis.RedisLock 满足这个接口。
type Locker interface {
	AcquireCtx(ctx context.Context) (bool, error)
	ReleaseCtx(ctx context.Context) (bool, error)
}

// Runner 一个定时任务。
type Runner struct {
	name     string
	interval time.Duration
	fn       func(ctx context.Context) error
	runNow   bool
	locker   Locker

	cancel   context.CancelFunc
	stopOnce sync.Once
	stopCh   chan struct{}
	done     chan struct{}
}

// Option 配置项。
type Option func(*Runner)

// RunImmediately 启动时先执行一次，再按间隔执行。
func RunImmediately() Option {
	return func(r *Runner) { r.runNow = true }
}

// WithLocker 每一轮执行前先抢锁，抢不到就跳过这一轮：多个副本里同一时间只有一个在执行。
// 锁的过期时间要比一轮的执行时间长，否则执行到一半锁过期，另一个副本会同时开始。
func WithLocker(l Locker) Option {
	return func(r *Runner) { r.locker = l }
}

// Start 启动定时任务，立即返回。ctx 取消或调用 Stop 时退出。
// fn 返回的错误由 Runner 记日志、计入指标。
func Start(parent context.Context, name string, interval time.Duration, fn func(ctx context.Context) error, opts ...Option) *Runner {
	ctx, cancel := context.WithCancel(parent)
	r := &Runner{
		name:     name,
		interval: interval,
		fn:       fn,
		cancel:   cancel,
		stopCh:   make(chan struct{}),
		done:     make(chan struct{}),
	}
	for _, opt := range opts {
		opt(r)
	}
	intervalSeconds.Set(interval.Seconds(), name)
	go r.loop(ctx)
	return r
}

func (r *Runner) loop(ctx context.Context) {
	defer close(r.done)
	appLogger.Infof("%s started, interval=%s", r.name, r.interval)

	if r.runNow {
		r.runOnce(ctx)
	}
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			appLogger.Infof("%s stopped: %v", r.name, ctx.Err())
			return
		case <-r.stopCh:
			appLogger.Infof("%s stopped", r.name)
			return
		case <-ticker.C:
			// select 在多个分支同时就绪时随机选一个：上一轮执行期间来了 Stop，又缓存了一个 tick，
			// 可能先选中 tick。所以开跑之前再确认一次没有被叫停
			if r.stopping(ctx) {
				return
			}
			// 上一轮跑得比间隔还久时，ticker 只会缓存一个 tick，不会堆积：慢了就少跑几轮，不会连着补跑
			r.runOnce(ctx)
		}
	}
}

func (r *Runner) stopping(ctx context.Context) bool {
	select {
	case <-r.stopCh:
		return true
	default:
		return ctx.Err() != nil
	}
}

// runOnce 执行一轮：抢锁（如果配置了）、恢复 panic。
func (r *Runner) runOnce(ctx context.Context) {
	defer func() {
		if p := recover(); p != nil {
			observe(r.name, "panic")
			appLogger.Errorf("%s panicked: %v\n%s", r.name, p, debug.Stack())
		}
	}()

	if r.locker != nil {
		ok, err := r.locker.AcquireCtx(ctx)
		if err != nil {
			observe(r.name, "lock_error")
			appLogger.Errorf("%s acquire lock failed: %v", r.name, err)
			return
		}
		if !ok {
			observe(r.name, "skipped")
			appLogger.Debugf("%s skipped: another replica holds the lock", r.name)
			return
		}
		defer func() {
			// 用独立的 ctx 释放：Stop 取消了 ctx 也要把锁还回去，不然别的副本要等它过期
			releaseCtx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			if _, err := r.locker.ReleaseCtx(releaseCtx); err != nil {
				appLogger.Errorf("%s release lock failed: %v", r.name, err)
			}
		}()
	}
	err := r.fn(ctx)
	switch {
	case err == nil:
		observe(r.name, "ok")
	case ctx.Err() != nil:
		// Stop 超过宽限期取消了这一轮：是关停，不是故障
		observe(r.name, "canceled")
		appLogger.Infof("%s canceled: %v", r.name, err)
	default:
		observe(r.name, "error")
		appLogger.Errorf("%s failed: %v", r.name, err)
	}
}

// Stop 停止定时任务，等正在执行的那一轮结束再返回。
// 等了 grace 还没结束，就取消它的 ctx（执行函数应该尊重 ctx），再最多等 grace。返回是否干净地停下了。
// 可以重复调用。
func (r *Runner) Stop(grace time.Duration) bool {
	r.stopOnce.Do(func() { close(r.stopCh) })
	select {
	case <-r.done:
		r.cancel()
		return true
	case <-time.After(grace):
	}
	r.cancel()
	select {
	case <-r.done:
		return true
	case <-time.After(grace):
		appLogger.Errorf("%s did not stop within %s", r.name, 2*grace)
		return false
	}
}

// StopAll 并行停止多个任务（nil 会被跳过），全部结束或超时后返回，总耗时最多 2×grace。
func StopAll(grace time.Duration, runners ...*Runner) {
	var wg sync.WaitGroup
	for _, r := range runners {
		if r == nil {
			continue
		}
		wg.Add(1)
		go func(r *Runner) {
			defer wg.Done()
			r.Stop(grace)
		}(r)
	}
	wg.Wait()
}

// String 方便日志。
func (r *Runner) String() string {
	return fmt.Sprintf("periodic(%s, every %s)", r.name, r.interval)
}
