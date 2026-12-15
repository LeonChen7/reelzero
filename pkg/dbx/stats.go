package dbx

import (
	"database/sql"
	"time"

	"github.com/zeromicro/go-zero/core/metric"
)

// 连接池指标：池子打满时请求排队等连接，接口变慢但 MySQL 的慢查询日志里什么都没有。
// 有了等待次数和等待时长，才能把“DB 慢”和“连接不够”分开。
var (
	poolConns = metric.NewGaugeVec(&metric.GaugeVecOpts{
		Namespace: "reelzero", Subsystem: "db_pool", Name: "connections",
		Help:   "Connections in the database/sql pool by state: in_use, idle, max_open.",
		Labels: []string{"db", "state"},
	})
	poolWaits = metric.NewCounterVec(&metric.CounterVecOpts{
		Namespace: "reelzero", Subsystem: "db_pool", Name: "waits_total",
		Help:   "Times a query had to wait for a free connection.",
		Labels: []string{"db"},
	})
	poolWaitSeconds = metric.NewCounterVec(&metric.CounterVecOpts{
		Namespace: "reelzero", Subsystem: "db_pool", Name: "wait_seconds_total",
		Help:   "Total time spent waiting for a free connection.",
		Labels: []string{"db"},
	})
)

const poolSampleInterval = 10 * time.Second

type statsSource interface {
	Stats() sql.DBStats
}

type poolSnapshot struct {
	inUse, idle, maxOpen int
}

// poolSampler 定时读 sql.DB.Stats()。WaitCount / WaitDuration 是累计值，换算成增量加到 counter 上。
type poolSampler struct {
	name     string
	src      statsSource
	lastN    int64
	lastWait time.Duration
	report   func(p poolSnapshot, newWaits int64, newWait time.Duration)
}

func newPoolSampler(name string, src statsSource) *poolSampler {
	s := &poolSampler{name: name, src: src}
	s.report = func(p poolSnapshot, newWaits int64, newWait time.Duration) {
		poolConns.Set(float64(p.inUse), name, "in_use")
		poolConns.Set(float64(p.idle), name, "idle")
		poolConns.Set(float64(p.maxOpen), name, "max_open")
		if newWaits > 0 {
			poolWaits.Add(float64(newWaits), name)
		}
		if newWait > 0 {
			poolWaitSeconds.Add(newWait.Seconds(), name)
		}
	}
	return s
}

func (s *poolSampler) sample() {
	st := s.src.Stats()
	newWaits := st.WaitCount - s.lastN
	newWait := st.WaitDuration - s.lastWait
	s.lastN, s.lastWait = st.WaitCount, st.WaitDuration
	s.report(poolSnapshot{inUse: st.InUse, idle: st.Idle, maxOpen: st.MaxOpenConnections}, newWaits, newWait)
}

// watchPool 后台每 poolSampleInterval 采一次，跟进程同生命周期。
func watchPool(name string, src statsSource) {
	s := newPoolSampler(name, src)
	s.sample()
	go func() {
		t := time.NewTicker(poolSampleInterval)
		defer t.Stop()
		for range t.C {
			s.sample()
		}
	}()
}
