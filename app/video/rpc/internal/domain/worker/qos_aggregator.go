package worker

import (
	"context"
	"strconv"
	"time"

	"go_zero-tiktok/app/video/rpc/internal/domain"
	"go_zero-tiktok/pkg/contract"
	appLogger "go_zero-tiktok/pkg/logger"
	"go_zero-tiktok/pkg/periodic"

	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/core/stores/redis"
)

// QoSAggregator 定期把 playback_qos_reports 原始上报聚合成 video_qos_stat 指标。
//
// 每一轮：从水位线 last_id 往后读一批新上报 → 找出涉及的视频 → 用这些视频最近 window 内的
// 全部上报重算指标（重算是幂等的，重复跑结果一样）→ 推进水位线。
//   - 重算只看最近 window（默认 30 天），有 (video_id, created_at) 索引可用，老问题也会随时间淡出；
//   - 一轮里连续处理多批，直到读到不满一批的为止（最多 maxBatches 批），积压才追得上；
//   - 循环交给 periodic.Runner：Stop 会等这一轮结束，多副本时用锁只让一个副本跑。
type QoSAggregator struct {
	qosRepo     domain.IPlaybackQoSRepo
	qosStatRepo domain.IVideoQoSRepo
	rdb         *redis.Redis
	interval    time.Duration
	batchSize   int32
	lastIDKey   string
	window      time.Duration
	maxBatches  int
	locker      periodic.Locker
	now         func() time.Time

	runner *periodic.Runner
}

// AggregatorOption 配置函数。
type AggregatorOption func(*QoSAggregator)

func WithAggregateInterval(d time.Duration) AggregatorOption {
	return func(a *QoSAggregator) { a.interval = d }
}

func WithAggregateBatchSize(n int32) AggregatorOption {
	return func(a *QoSAggregator) { a.batchSize = n }
}

func WithLastIDRedisKey(key string) AggregatorOption {
	return func(a *QoSAggregator) { a.lastIDKey = key }
}

// WithAggregateWindow 只用最近 d 内的上报计算指标。
func WithAggregateWindow(d time.Duration) AggregatorOption {
	return func(a *QoSAggregator) { a.window = d }
}

// WithMaxBatchesPerRun 一轮最多连续处理 n 批。
func WithMaxBatchesPerRun(n int) AggregatorOption {
	return func(a *QoSAggregator) { a.maxBatches = n }
}

// WithAggregatorLocker 多副本时只让拿到锁的副本聚合。
func WithAggregatorLocker(l periodic.Locker) AggregatorOption {
	return func(a *QoSAggregator) { a.locker = l }
}

// NewQoSAggregator 创建 QoS 聚合器。
func NewQoSAggregator(
	qosRepo domain.IPlaybackQoSRepo,
	qosStatRepo domain.IVideoQoSRepo,
	rdb *redis.Redis,
	opts ...AggregatorOption,
) *QoSAggregator {
	a := &QoSAggregator{
		qosRepo:     qosRepo,
		qosStatRepo: qosStatRepo,
		rdb:         rdb,
		interval:    5 * time.Minute,
		batchSize:   5000,
		lastIDKey:   "qos:aggregator:last_id",
		window:      30 * 24 * time.Hour,
		maxBatches:  20,
		now:         time.Now,
	}
	for _, opt := range opts {
		opt(a)
	}
	return a
}

// Start 启动后台定时聚合（启动时先跑一次）。
func (a *QoSAggregator) Start(ctx context.Context) {
	appLogger.Info("QoSAggregator starting")
	opts := []periodic.Option{periodic.RunImmediately()}
	if a.locker != nil {
		opts = append(opts, periodic.WithLocker(a.locker))
	}
	a.runner = periodic.Start(ctx, "QoSAggregator", a.interval, func(ctx context.Context) {
		if err := a.aggregateOnce(ctx); err != nil {
			appLogger.Errorf("QoSAggregator aggregation failed: %v", err)
		}
	}, opts...)
}

// Stop 停止，并等正在进行的这一轮结束（宽限期见 periodic.DefaultStopGrace）。
// 被取消的那一批不会推进水位线，下次启动会重新处理，重算是幂等的所以没关系。
func (a *QoSAggregator) Stop() {
	if a.runner != nil {
		a.runner.Stop(periodic.DefaultStopGrace)
	}
}

// aggregateOnce 一轮：连续处理多批，直到读到不满一批（追上了）或者达到 maxBatches。
// 每轮只处理一批的话，吞吐上限是“一批 / 间隔”，写入一快积压就只增不减。
func (a *QoSAggregator) aggregateOnce(ctx context.Context) error {
	if a.qosRepo == nil || a.qosStatRepo == nil {
		return nil
	}
	maxBatches := a.maxBatches
	if maxBatches <= 0 {
		maxBatches = 1
	}
	for i := 0; i < maxBatches; i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := a.aggregateBatch(ctx)
		if err != nil {
			return err
		}
		if n < int(a.batchSize) {
			return nil
		}
	}
	appLogger.Infof("QoSAggregator hit %d batches in one run, backlog remains", maxBatches)
	return nil
}

// aggregateBatch 处理水位线之后的一批上报，返回这一批的条数。
func (a *QoSAggregator) aggregateBatch(ctx context.Context) (int, error) {
	lastID, err := a.loadLastID(ctx)
	if err != nil {
		return 0, err
	}

	reports, err := a.qosRepo.GetReportsAfterID(ctx, lastID, a.batchSize)
	if err != nil {
		return 0, err
	}
	if len(reports) == 0 {
		return 0, nil
	}

	videoIDs := distinctVideoIDs(reports)
	since := a.now().Add(-a.window)
	windowReports, err := a.qosRepo.GetReportsByVideoIDs(ctx, videoIDs, since)
	if err != nil {
		return 0, err
	}

	metrics := aggregateMetrics(windowReports)
	for vid, m := range metrics {
		if err := a.qosStatRepo.UpdateQoSAggregates(ctx, vid, m); err != nil {
			return 0, err
		}
	}

	newLastID := maxReportID(reports)
	if err := a.saveLastID(ctx, newLastID); err != nil {
		logx.Errorf("QoSAggregator save last_id %d failed: %v", newLastID, err)
		return 0, err
	}

	appLogger.Infof("QoSAggregator aggregated %d reports for %d videos, last_id=%d", len(reports), len(metrics), newLastID)
	return len(reports), nil
}

func (a *QoSAggregator) loadLastID(ctx context.Context) (int64, error) {
	if a.rdb == nil {
		return 0, nil
	}
	val, err := a.rdb.GetCtx(ctx, a.lastIDKey)
	if err != nil {
		// Redis 未命中视为从 0 开始
		if err == redis.Nil {
			return 0, nil
		}
		return 0, err
	}
	id, _ := strconv.ParseInt(val, 10, 64)
	return id, nil
}

func (a *QoSAggregator) saveLastID(ctx context.Context, lastID int64) error {
	if a.rdb == nil {
		return nil
	}
	return a.rdb.SetexCtx(ctx, a.lastIDKey, strconv.FormatInt(lastID, 10), int(7*24*time.Hour.Seconds()))
}

func distinctVideoIDs(reports []*types.PlaybackQoSReport) []int64 {
	seen := make(map[int64]struct{}, len(reports))
	result := make([]int64, 0, len(reports))
	for _, r := range reports {
		if r == nil {
			continue
		}
		if _, ok := seen[r.VideoID]; ok {
			continue
		}
		seen[r.VideoID] = struct{}{}
		result = append(result, r.VideoID)
	}
	return result
}

func maxReportID(reports []*types.PlaybackQoSReport) int64 {
	var maxID int64
	for _, r := range reports {
		if r != nil && r.ID > maxID {
			maxID = r.ID
		}
	}
	return maxID
}

// aggregateMetrics 按 video_id 聚合 QoS 指标。
func aggregateMetrics(reports []*types.PlaybackQoSReport) map[int64]types.VideoQoSMetrics {
	groups := make(map[int64][]*types.PlaybackQoSReport)
	for _, r := range reports {
		if r == nil {
			continue
		}
		groups[r.VideoID] = append(groups[r.VideoID], r)
	}

	result := make(map[int64]types.VideoQoSMetrics, len(groups))
	for vid, list := range groups {
		result[vid] = calcVideoQoSMetrics(list)
	}
	return result
}

func calcVideoQoSMetrics(reports []*types.PlaybackQoSReport) types.VideoQoSMetrics {
	var (
		totalCount      int64
		completionSum   float64
		completionCount int64
		stallReports    int64
		errorReports    int64
		bufferedMsSum   int64
		stallCountSum   int64
		bitrateSum      int64
		bitrateCount    int64
	)

	for _, r := range reports {
		if r == nil {
			continue
		}
		totalCount++

		if r.DurationMs > 0 && r.PlayedMs >= 0 {
			completionSum += float64(r.PlayedMs) / float64(r.DurationMs)
			completionCount++
		}

		if r.StallCount > 0 {
			stallReports++
		}
		stallCountSum += int64(r.StallCount)

		if r.ErrorCode != 0 {
			errorReports++
		}

		bufferedMsSum += r.BufferedMs

		if r.BitrateKbps > 0 {
			bitrateSum += int64(r.BitrateKbps)
			bitrateCount++
		}
	}

	if totalCount == 0 {
		return types.VideoQoSMetrics{}
	}

	m := types.VideoQoSMetrics{
		ReportCount:   totalCount,
		AvgBufferedMs: bufferedMsSum / totalCount,
		AvgStallCount: int32(stallCountSum / totalCount),
		StallRate:     int32(stallReports * 10000 / totalCount),
		ErrorRate:     int32(errorReports * 10000 / totalCount),
	}

	if completionCount > 0 {
		m.CompletionRate = int32(completionSum / float64(completionCount) * 10000)
	}
	if bitrateCount > 0 {
		m.AvgBitrateKbps = int32(bitrateSum / bitrateCount)
	}

	return m
}
