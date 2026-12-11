package worker

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

type countingRefresher struct{ calls int32 }

func (c *countingRefresher) RefreshHotScores(context.Context, int) (int, error) {
	atomic.AddInt32(&c.calls, 1)
	return 0, nil
}

// 配了重算就会按间隔定时调用；Stop 之后不再调用。
func TestHotScoreCleanerRefreshesPeriodically(t *testing.T) {
	r := &countingRefresher{}
	c := NewHotScoreCleaner(nil, WithCleanupInterval(time.Hour), WithScoreRefresh(r, 10*time.Millisecond))
	c.Start(context.Background())
	time.Sleep(55 * time.Millisecond)
	c.Stop()
	n := atomic.LoadInt32(&r.calls)
	if n < 3 {
		t.Fatalf("refreshed %d times in ~55ms with a 10ms interval", n)
	}
	time.Sleep(30 * time.Millisecond)
	if atomic.LoadInt32(&r.calls) > n+1 {
		t.Fatal("kept refreshing after Stop")
	}
}

// 没配重算时只启动清理任务，Stop 也不会因为重算任务是 nil 而出错。
func TestHotScoreCleanerWithoutRefresh(t *testing.T) {
	c := NewHotScoreCleaner(nil, WithCleanupInterval(time.Hour))
	c.Start(context.Background())
	time.Sleep(20 * time.Millisecond)
	c.Stop()
}
