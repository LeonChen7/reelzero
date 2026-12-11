package periodic

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/zeromicro/go-zero/core/stores/redis"
)

func newRedis(t *testing.T) (*redis.Redis, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	return redis.MustNewRedis(redis.RedisConf{Host: mr.Addr(), Type: redis.NodeType}), mr
}

// 两个“副本”各自 new 一把同名锁（各自随机 token），用真的 go-zero RedisLock：
// 任何时刻最多只有一个副本在执行。
func TestRedisLockOneReplicaAtATime(t *testing.T) {
	rdb, _ := newRedis(t)
	var running, maxRunning, rounds int32
	job := func(ctx context.Context) {
		n := atomic.AddInt32(&running, 1)
		for {
			m := atomic.LoadInt32(&maxRunning)
			if n <= m || atomic.CompareAndSwapInt32(&maxRunning, m, n) {
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
		atomic.AddInt32(&running, -1)
		atomic.AddInt32(&rounds, 1)
	}
	var runners []*Runner
	for i := 0; i < 3; i++ {
		l := redis.NewRedisLock(rdb, "lock:test")
		l.SetExpire(10)
		runners = append(runners, Start(context.Background(), "replica", 5*time.Millisecond, job, WithLocker(l)))
	}
	time.Sleep(200 * time.Millisecond)
	for _, r := range runners {
		r.Stop(time.Second)
	}
	if atomic.LoadInt32(&maxRunning) != 1 {
		t.Fatalf("%d replicas ran at the same time", maxRunning)
	}
	if atomic.LoadInt32(&rounds) < 3 {
		t.Fatalf("only %d rounds ran in 200ms", rounds)
	}
}

// 坑：go-zero 的 RedisLock 不调 SetExpire 时过期时间是 0 秒 + 500ms 容差。
// 一轮要跑几秒的任务，半秒后锁就没了，别的副本会同时开跑。
func TestRedisLockDefaultExpireIsHalfASecond(t *testing.T) {
	rdb, mr := newRedis(t)
	ctx := context.Background()
	a := redis.NewRedisLock(rdb, "lock:test")
	b := redis.NewRedisLock(rdb, "lock:test")

	ok, err := a.AcquireCtx(ctx)
	if err != nil || !ok {
		t.Fatalf("a acquire: %v %v", ok, err)
	}
	if ok, _ := b.AcquireCtx(ctx); ok {
		t.Fatal("b got the lock while a holds it")
	}
	mr.FastForward(600 * time.Millisecond)
	if ok, _ := b.AcquireCtx(ctx); !ok {
		t.Fatal("expected a's lock to expire after ~500ms")
	}
}

// 坑：同一个锁对象不是计数锁。拿两次都返回成功，但释放一次就把锁删了。
// 所以 HotScoreCleaner 的清理和重算两个任务各用一把锁（不同的 key）。
func TestRedisLockIsNotCounting(t *testing.T) {
	rdb, _ := newRedis(t)
	ctx := context.Background()
	shared := redis.NewRedisLock(rdb, "lock:test")
	shared.SetExpire(60)
	other := redis.NewRedisLock(rdb, "lock:test")

	ok1, _ := shared.AcquireCtx(ctx) // 任务 A 开始
	ok2, _ := shared.AcquireCtx(ctx) // 任务 B 开始：同一个 token，又“拿到了”
	if !ok1 || !ok2 {
		t.Fatalf("re-acquire with the same token should succeed: %v %v", ok1, ok2)
	}
	_, _ = shared.ReleaseCtx(ctx) // 任务 B 结束
	if ok, _ := other.AcquireCtx(ctx); !ok {
		t.Fatal("expected the key to be gone after one release")
	}
	// 任务 A 还在跑，另一个副本已经拿到了锁
}
