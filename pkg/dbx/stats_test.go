package dbx

import (
	"database/sql"
	"testing"
	"time"
)

type fakeStats struct{ s sql.DBStats }

func (f *fakeStats) Stats() sql.DBStats { return f.s }

// 连接池打满时请求在等连接，延迟上去了但 DB 本身不慢：没有等待次数和等待时长，排查时只能猜。
func TestPoolSamplerReportsWaits(t *testing.T) {
	src := &fakeStats{}
	got := poolSnapshot{}
	waits, waited := int64(0), time.Duration(0)
	s := newPoolSampler("video", src)
	s.report = func(p poolSnapshot, newWaits int64, newWait time.Duration) {
		got = p
		waits += newWaits
		waited += newWait
	}

	src.s = sql.DBStats{MaxOpenConnections: 20, OpenConnections: 20, InUse: 20, WaitCount: 3, WaitDuration: 300 * time.Millisecond}
	s.sample()
	src.s = sql.DBStats{MaxOpenConnections: 20, OpenConnections: 20, InUse: 18, Idle: 2, WaitCount: 5, WaitDuration: 500 * time.Millisecond}
	s.sample()

	if got.inUse != 18 || got.idle != 2 || got.maxOpen != 20 {
		t.Fatalf("snapshot = %+v", got)
	}
	if waits != 5 || waited != 500*time.Millisecond {
		t.Fatalf("waits = %d over %v, want 5 over 500ms", waits, waited)
	}
}
