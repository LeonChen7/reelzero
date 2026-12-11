package worker

import (
	"context"
	"time"

	"go_zero-tiktok/app/video/rpc/internal/domain"
	appLogger "go_zero-tiktok/pkg/logger"
	"go_zero-tiktok/pkg/periodic"
)

// HotScoreCleaner 定期维护热门榜。
// 1. 删除超过滑动窗口未活跃的视频；
// 2. 裁剪热度榜，只保留 Top keepTopN；
// 3. 每隔 refreshInterval 按当前时间重算榜上视频的热度分，让没有新互动的视频也能随时间衰减。
type HotScoreCleaner struct {
	feedRepo        domain.IFeedRepo
	interval        time.Duration
	window          time.Duration
	keepTopN        int
	refresher       HotScoreRefresher
	refreshInterval time.Duration
	cleanupLock     periodic.Locker
	refreshLock     periodic.Locker

	cleanupRunner *periodic.Runner
	refreshRunner *periodic.Runner
}

// HotScoreRefresher 按当前时间重算热度分（由 VideoService 实现）。
type HotScoreRefresher interface {
	RefreshHotScores(ctx context.Context, limit int) (int, error)
}

// CleanerOption 配置函数。
type CleanerOption func(*HotScoreCleaner)

func WithCleanupInterval(d time.Duration) CleanerOption {
	return func(c *HotScoreCleaner) { c.interval = d }
}

func WithCleanupWindow(d time.Duration) CleanerOption {
	return func(c *HotScoreCleaner) { c.window = d }
}

func WithKeepTopN(n int) CleanerOption {
	return func(c *HotScoreCleaner) { c.keepTopN = n }
}

// WithCleanerLocks 多副本时清理和重算都只让一个副本做。两件事本身都是幂等的，锁只是省掉重复的工作。
// 两个任务要用两把锁：go-zero 的 RedisLock 对同一个持有者是可重入的，共用一把的话，
// 重算跑完释放锁时会把还在进行的清理的锁也释放掉。
func WithCleanerLocks(cleanup, refresh periodic.Locker) CleanerOption {
	return func(c *HotScoreCleaner) { c.cleanupLock, c.refreshLock = cleanup, refresh }
}

// WithScoreRefresh 定时重算热度分；interval <= 0 表示不重算。
func WithScoreRefresh(r HotScoreRefresher, interval time.Duration) CleanerOption {
	return func(c *HotScoreCleaner) { c.refresher, c.refreshInterval = r, interval }
}

// NewHotScoreCleaner 创建清理器。
func NewHotScoreCleaner(feedRepo domain.IFeedRepo, opts ...CleanerOption) *HotScoreCleaner {
	c := &HotScoreCleaner{
		feedRepo: feedRepo,
		interval: 24 * time.Hour,
		window:   24 * time.Hour,
		keepTopN: 10000,
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// Start 启动两个定时任务：清理（启动时先跑一次）和重算。
func (c *HotScoreCleaner) Start(ctx context.Context) {
	cleanupOpts := []periodic.Option{periodic.RunImmediately()}
	if c.cleanupLock != nil {
		cleanupOpts = append(cleanupOpts, periodic.WithLocker(c.cleanupLock))
	}
	c.cleanupRunner = periodic.Start(ctx, "HotScoreCleaner.cleanup", c.interval, func(ctx context.Context) {
		if err := c.cleanupOnce(ctx); err != nil {
			appLogger.Errorf("HotScoreCleaner cleanup failed: %v", err)
		}
	}, cleanupOpts...)
	if c.refresher != nil && c.refreshInterval > 0 {
		var refreshOpts []periodic.Option
		if c.refreshLock != nil {
			refreshOpts = append(refreshOpts, periodic.WithLocker(c.refreshLock))
		}
		c.refreshRunner = periodic.Start(ctx, "HotScoreCleaner.refresh", c.refreshInterval, c.refreshOnce, refreshOpts...)
	}
}

// Stop 并行停止两个任务，等正在执行的那一轮结束（宽限期见 periodic.DefaultStopGrace）。
func (c *HotScoreCleaner) Stop() {
	periodic.StopAll(periodic.DefaultStopGrace, c.cleanupRunner, c.refreshRunner)
}

// refreshOnce 重算一次热度分，失败只记日志，下个周期再试。
func (c *HotScoreCleaner) refreshOnce(ctx context.Context) {
	n, err := c.refresher.RefreshHotScores(ctx, c.keepTopN)
	if err != nil {
		appLogger.Errorf("HotScoreCleaner refresh failed: %v", err)
		return
	}
	appLogger.Infof("HotScoreCleaner refreshed %d hot scores", n)
}

// cleanupOnce 执行一次清理：删除过期成员 + 裁剪规模。
func (c *HotScoreCleaner) cleanupOnce(ctx context.Context) error {
	if c.feedRepo == nil {
		return nil
	}

	cutoffMs := time.Now().Add(-c.window).UnixMilli()
	appLogger.Infof("HotScoreCleaner cleanup start, cutoff=%d, keepTopN=%d", cutoffMs, c.keepTopN)

	if err := c.feedRepo.CleanupExpiredHotVideos(ctx, cutoffMs, c.keepTopN); err != nil {
		return err
	}

	appLogger.Info("HotScoreCleaner cleanup done")
	return nil
}
