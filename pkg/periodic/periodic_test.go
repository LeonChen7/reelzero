package periodic

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// start 让不关心返回值的测试任务写起来短一点。
func start(parent context.Context, name string, interval time.Duration, fn func(context.Context), opts ...Option) *Runner {
	return Start(parent, name, interval, func(ctx context.Context) error { fn(ctx); return nil }, opts...)
}

func TestRunnerRunsAndStops(t *testing.T) {
	var n int32
	r := start(context.Background(), "t", 5*time.Millisecond, func(context.Context) { atomic.AddInt32(&n, 1) }, RunImmediately())
	time.Sleep(30 * time.Millisecond)
	if !r.Stop(time.Second) {
		t.Fatal("did not stop")
	}
	got := atomic.LoadInt32(&n)
	if got < 3 {
		t.Fatalf("ran %d times in 30ms with a 5ms interval", got)
	}
	time.Sleep(20 * time.Millisecond)
	if atomic.LoadInt32(&n) != got {
		t.Fatal("kept running after Stop returned")
	}
	r.Stop(time.Second) // 重复调用没问题
}

// Stop 要等正在执行的那一轮跑完再返回。
func TestStopWaitsForTheRunningRound(t *testing.T) {
	started := make(chan struct{})
	var finished int32
	r := start(context.Background(), "t", time.Hour, func(context.Context) {
		close(started)
		time.Sleep(50 * time.Millisecond)
		atomic.StoreInt32(&finished, 1)
	}, RunImmediately())
	<-started
	if !r.Stop(time.Second) {
		t.Fatal("did not stop")
	}
	if atomic.LoadInt32(&finished) != 1 {
		t.Fatal("Stop returned while a round was still running")
	}
}

// 一轮跑得太久：宽限期过后取消它的 ctx。
func TestStopCancelsASlowRoundAfterGrace(t *testing.T) {
	started := make(chan struct{})
	var sawCancel int32
	r := start(context.Background(), "t", time.Hour, func(ctx context.Context) {
		close(started)
		<-ctx.Done()
		atomic.StoreInt32(&sawCancel, 1)
	}, RunImmediately())
	<-started
	begin := time.Now()
	if !r.Stop(20 * time.Millisecond) {
		t.Fatal("did not stop after cancelling")
	}
	if atomic.LoadInt32(&sawCancel) != 1 || time.Since(begin) > time.Second {
		t.Fatal("the slow round was not cancelled after the grace period")
	}
}

// goroutine 里没被 recover 的 panic 会让整个进程退出。这一轮要被恢复、记日志，下一轮照常运行。
func TestPanicDoesNotKillTheLoop(t *testing.T) {
	var n int32
	r := start(context.Background(), "t", 5*time.Millisecond, func(context.Context) {
		if atomic.AddInt32(&n, 1) == 1 {
			panic("boom")
		}
	}, RunImmediately())
	time.Sleep(30 * time.Millisecond)
	r.Stop(time.Second)
	if atomic.LoadInt32(&n) < 2 {
		t.Fatal("the loop died after a panic")
	}
}

// 一个内存里的锁：同一时间只有一个持有者。
type memLock struct {
	mu     *sync.Mutex
	holder *string
	me     string
	fail   bool
}

func (l *memLock) AcquireCtx(context.Context) (bool, error) {
	if l.fail {
		return false, errors.New("redis down")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if *l.holder != "" && *l.holder != l.me {
		return false, nil
	}
	*l.holder = l.me
	return true, nil
}

func (l *memLock) ReleaseCtx(context.Context) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if *l.holder == l.me {
		*l.holder = ""
		return true, nil
	}
	return false, nil
}

// 两个“副本”同时跑同一个任务：任何时刻最多一个在执行。
func TestLockerKeepsReplicasFromOverlapping(t *testing.T) {
	var mu sync.Mutex
	holder := ""
	var running, overlap, total int32
	job := func(context.Context) {
		if atomic.AddInt32(&running, 1) > 1 {
			atomic.StoreInt32(&overlap, 1)
		}
		atomic.AddInt32(&total, 1)
		time.Sleep(3 * time.Millisecond)
		atomic.AddInt32(&running, -1)
	}
	a := start(context.Background(), "a", 2*time.Millisecond, job, WithLocker(&memLock{mu: &mu, holder: &holder, me: "a"}))
	b := start(context.Background(), "b", 2*time.Millisecond, job, WithLocker(&memLock{mu: &mu, holder: &holder, me: "b"}))
	time.Sleep(60 * time.Millisecond)
	a.Stop(time.Second)
	b.Stop(time.Second)
	if atomic.LoadInt32(&overlap) == 1 {
		t.Fatal("two replicas ran the job at the same time")
	}
	if atomic.LoadInt32(&total) == 0 {
		t.Fatal("nobody ran the job")
	}
}

// 抢锁出错（Redis 挂了）时跳过这一轮，不是照跑。
func TestLockErrorSkipsTheRound(t *testing.T) {
	var mu sync.Mutex
	holder := ""
	var n int32
	r := start(context.Background(), "t", time.Hour, func(context.Context) { atomic.AddInt32(&n, 1) },
		RunImmediately(), WithLocker(&memLock{mu: &mu, holder: &holder, fail: true}))
	time.Sleep(10 * time.Millisecond)
	r.Stop(time.Second)
	if atomic.LoadInt32(&n) != 0 {
		t.Fatal("ran without the lock")
	}
}

// StopAll 并行停：两个各要 100ms 才能跑完的任务，一起停总共约 100ms，而不是 200ms。
func TestStopAllStopsInParallel(t *testing.T) {
	started := make(chan struct{}, 2)
	slow := func(ctx context.Context) {
		started <- struct{}{}
		time.Sleep(100 * time.Millisecond)
	}
	a := start(context.Background(), "a", time.Hour, slow, RunImmediately())
	b := start(context.Background(), "b", time.Hour, slow, RunImmediately())
	<-started
	<-started
	begin := time.Now()
	StopAll(time.Second, a, nil, b)
	if d := time.Since(begin); d > 180*time.Millisecond {
		t.Fatalf("StopAll took %s, looks sequential", d)
	}
}

// outcomes 替换 observe，收集每一轮的结果。
func outcomes(t *testing.T) func() []string {
	var mu sync.Mutex
	var got []string
	old := observe
	observe = func(name, outcome string) {
		mu.Lock()
		got = append(got, outcome)
		mu.Unlock()
	}
	t.Cleanup(func() { observe = old })
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), got...)
	}
}

// 每一轮的结果都要进指标：成功、返回错误、panic、锁被占、抢锁出错、关停时被取消。
func TestOutcomesAreObserved(t *testing.T) {
	got := outcomes(t)
	var n int32
	r := Start(context.Background(), "t", 2*time.Millisecond, func(ctx context.Context) error {
		switch atomic.AddInt32(&n, 1) {
		case 1:
			return nil
		case 2:
			return errors.New("mysql down")
		case 3:
			panic("boom")
		default:
			<-ctx.Done()
			return ctx.Err()
		}
	}, RunImmediately())
	for atomic.LoadInt32(&n) < 4 {
		time.Sleep(time.Millisecond)
	}
	r.Stop(5 * time.Millisecond)
	want := []string{"ok", "error", "panic", "canceled"}
	if g := got(); len(g) != 4 || g[0] != want[0] || g[1] != want[1] || g[2] != want[2] || g[3] != want[3] {
		t.Fatalf("outcomes = %v, want %v", g, want)
	}

	var mu sync.Mutex
	holder := "someone-else"
	got = outcomes(t)
	r = start(context.Background(), "t", time.Hour, func(context.Context) {}, RunImmediately(), WithLocker(&memLock{mu: &mu, holder: &holder, me: "me"}))
	time.Sleep(10 * time.Millisecond)
	r.Stop(time.Second)
	r = start(context.Background(), "t", time.Hour, func(context.Context) {}, RunImmediately(), WithLocker(&memLock{mu: &mu, holder: &holder, fail: true}))
	time.Sleep(10 * time.Millisecond)
	r.Stop(time.Second)
	if g := got(); len(g) != 2 || g[0] != "skipped" || g[1] != "lock_error" {
		t.Fatalf("outcomes = %v", g)
	}
}
