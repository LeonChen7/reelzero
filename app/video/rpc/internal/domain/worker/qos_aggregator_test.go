package worker

import (
	"context"
	"sync"
	"testing"
	"time"

	"go_zero-tiktok/pkg/contract"
	"go_zero-tiktok/pkg/testutil"

	"github.com/alicebob/miniredis/v2"
	"github.com/zeromicro/go-zero/core/stores/redis"
)

func TestCalcVideoQoSMetrics(t *testing.T) {
	reports := []*types.PlaybackQoSReport{
		{VideoID: 1, EventType: "complete", DurationMs: 10000, PlayedMs: 10000, BitrateKbps: 2000, BufferedMs: 100, StallCount: 0, ErrorCode: 0},
		{VideoID: 1, EventType: "complete", DurationMs: 10000, PlayedMs: 5000, BitrateKbps: 3000, BufferedMs: 200, StallCount: 1, ErrorCode: 0},
		{VideoID: 1, EventType: "error", DurationMs: 0, PlayedMs: 0, BitrateKbps: 0, BufferedMs: 0, StallCount: 0, ErrorCode: 500},
	}

	m := calcVideoQoSMetrics(reports)

	// completion = (1 + 0.5) / 2 = 0.75 -> 7500
	testutil.AssertEqual(t, m.CompletionRate, int32(7500))
	// stall rate = 1/3 -> 3333
	testutil.AssertEqual(t, m.StallRate, int32(3333))
	// error rate = 1/3 -> 3333
	testutil.AssertEqual(t, m.ErrorRate, int32(3333))
	// avg bitrate = (2000+3000)/2 = 2500
	testutil.AssertEqual(t, m.AvgBitrateKbps, int32(2500))
	// avg buffered = (100+200+0)/3 = 100
	testutil.AssertEqual(t, m.AvgBufferedMs, int64(100))
	// avg stall count = (0+1+0)/3 = 0
	testutil.AssertEqual(t, m.AvgStallCount, int32(0))
	testutil.AssertEqual(t, m.ReportCount, int64(3))
}

func TestCalcVideoQoSMetrics_Empty(t *testing.T) {
	m := calcVideoQoSMetrics(nil)
	testutil.AssertEqual(t, m.ReportCount, int64(0))
}

// memQoS 内存版的上报表：按 id 递增保存，记录每条的写入时间。
type memQoS struct {
	mu        sync.Mutex
	reports   []*types.PlaybackQoSReport
	createdAt map[int64]time.Time
	scanned   int // GetReportsByVideoIDs 一共读出了多少行
}

func (m *memQoS) add(videoID int64, at time.Time, r types.PlaybackQoSReport) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.createdAt == nil {
		m.createdAt = map[int64]time.Time{}
	}
	r.ID = int64(len(m.reports) + 1)
	r.VideoID = videoID
	m.reports = append(m.reports, &r)
	m.createdAt[r.ID] = at
}

func (m *memQoS) CreateReport(context.Context, *types.PlaybackQoSReport) error { return nil }

func (m *memQoS) GetReportsAfterID(_ context.Context, lastID int64, limit int32) ([]*types.PlaybackQoSReport, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*types.PlaybackQoSReport
	for _, r := range m.reports {
		if r.ID > lastID && len(out) < int(limit) {
			out = append(out, r)
		}
	}
	return out, nil
}

func (m *memQoS) GetReportsByVideoIDs(_ context.Context, videoIDs []int64, since time.Time) ([]*types.PlaybackQoSReport, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	want := map[int64]bool{}
	for _, id := range videoIDs {
		want[id] = true
	}
	var out []*types.PlaybackQoSReport
	for _, r := range m.reports {
		if want[r.VideoID] && !m.createdAt[r.ID].Before(since) {
			out = append(out, r)
		}
	}
	m.scanned += len(out)
	return out, nil
}

type memQoSStat struct {
	mu sync.Mutex
	m  map[int64]types.VideoQoSMetrics
}

func (s *memQoSStat) UpdateQoSAggregates(_ context.Context, videoID int64, metrics types.VideoQoSMetrics) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[int64]types.VideoQoSMetrics{}
	}
	s.m[videoID] = metrics
	return nil
}

func (s *memQoSStat) GetQoSMetricsByVideoIDs(context.Context, []int64) (map[int64]types.VideoQoSMetrics, error) {
	return nil, nil
}

func newAggEnv(t *testing.T, opts ...AggregatorOption) (*QoSAggregator, *memQoS, *memQoSStat, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.MustNewRedis(redis.RedisConf{Host: mr.Addr(), Type: redis.NodeType})
	q, s := &memQoS{}, &memQoSStat{}
	return NewQoSAggregator(q, s, rdb, opts...), q, s, mr
}

func lastIDOf(t *testing.T, mr *miniredis.Miniredis) string {
	t.Helper()
	v, err := mr.Get("qos:aggregator:last_id")
	if err != nil {
		return ""
	}
	return v
}

// 攒了 25 条，一批 10 条：一轮要连着处理，直到读到不满一批（第 3 批只有 5 条），水位线到 25。
func TestAggregatorDrainsBacklogInOneRun(t *testing.T) {
	a, q, _, mr := newAggEnv(t, WithAggregateBatchSize(10))
	now := time.Now()
	for i := 0; i < 25; i++ {
		q.add(int64(i%3+1), now, types.PlaybackQoSReport{DurationMs: 1000, PlayedMs: 1000})
	}
	testutil.AssertNoErr(t, a.aggregateOnce(context.Background()))
	testutil.AssertEqual(t, lastIDOf(t, mr), "25")
}

// 积压特别多时，一轮最多处理 maxBatches 批就让出，剩下的留给下一轮，单轮耗时有上限。
func TestAggregatorStopsAtMaxBatches(t *testing.T) {
	a, q, _, mr := newAggEnv(t, WithAggregateBatchSize(10), WithMaxBatchesPerRun(3))
	now := time.Now()
	for i := 0; i < 100; i++ {
		q.add(1, now, types.PlaybackQoSReport{})
	}
	testutil.AssertNoErr(t, a.aggregateOnce(context.Background()))
	testutil.AssertEqual(t, lastIDOf(t, mr), "30")
	testutil.AssertNoErr(t, a.aggregateOnce(context.Background()))
	testutil.AssertEqual(t, lastIDOf(t, mr), "60")
}

// 视频 1 有 1000 条 40 天前的报错上报，今天来了 1 条正常的。
// 只读 30 天窗口：读 1 行，错误率 0；读全部历史的话是 1001 行，错误率被老数据钉在 99.9%。
func TestAggregatorRecomputesOnlyTheWindow(t *testing.T) {
	a, q, s, _ := newAggEnv(t, WithAggregateBatchSize(5000))
	now := time.Now()
	for i := 0; i < 1000; i++ {
		q.add(1, now.Add(-40*24*time.Hour), types.PlaybackQoSReport{ErrorCode: 500})
	}
	testutil.AssertNoErr(t, a.aggregateOnce(context.Background()))
	q.mu.Lock()
	q.scanned = 0
	q.mu.Unlock()

	q.add(1, now, types.PlaybackQoSReport{DurationMs: 1000, PlayedMs: 1000})
	testutil.AssertNoErr(t, a.aggregateOnce(context.Background()))

	testutil.AssertEqual(t, q.scanned, 1)
	testutil.AssertEqual(t, s.m[1].ReportCount, int64(1))
	testutil.AssertEqual(t, s.m[1].ErrorRate, int32(0))
}

// 关停时 ctx 被取消：这一批不处理、水位线不动，下次启动从原地继续。
func TestAggregatorCancelledRunKeepsWatermark(t *testing.T) {
	a, q, _, mr := newAggEnv(t, WithAggregateBatchSize(10))
	q.add(1, time.Now(), types.PlaybackQoSReport{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := a.aggregateOnce(ctx); err == nil {
		t.Fatal("expected ctx error")
	}
	testutil.AssertEqual(t, lastIDOf(t, mr), "")
}
