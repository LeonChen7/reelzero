package worker

import (
	"context"
	"sync"
	"time"

	"go_zero-tiktok/app/video/rpc/internal/domain"
	appLogger "go_zero-tiktok/pkg/logger"
)

// HotScoreCleaner 定期维护热门榜。
// 1. 删除超过滑动窗口未活跃的视频；
// 2. 裁剪热度榜，只保留 Top keepTopN；
// 3. 每隔 refreshInterval 按当前时间重算榜上视频的热度分，让没有新互动的视频也能随时间衰减（s09）。
type HotScoreCleaner struct {
	feedRepo        domain.IFeedRepo
	interval        time.Duration
	window          time.Duration
	keepTopN        int
	refresher       HotScoreRefresher
	refreshInterval time.Duration
	stopOnce        sync.Once
	stopCh          chan struct{}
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
		stopCh:   make(chan struct{}),
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// Start 启动后台定时清理循环。
func (c *HotScoreCleaner) Start(ctx context.Context) {
	appLogger.Info("HotScoreCleaner starting")
	go func() {
		// 启动时立即执行一次清理
		if err := c.cleanupOnce(ctx); err != nil {
			appLogger.Errorf("HotScoreCleaner initial cleanup failed: %v", err)
		}

		ticker := time.NewTicker(c.interval)
		defer ticker.Stop()

		// 不重算时用一个永远不会触发的 channel：从 nil channel 接收会一直阻塞，select 里这个分支等于不存在
		var refreshC <-chan time.Time
		if c.refresher != nil && c.refreshInterval > 0 {
			refresh := time.NewTicker(c.refreshInterval)
			defer refresh.Stop()
			refreshC = refresh.C
		}

		for {
			select {
			case <-refreshC:
				c.refreshOnce(ctx)
			case <-ctx.Done():
				appLogger.Infof("HotScoreCleaner stopped: %v", ctx.Err())
				return
			case <-c.stopCh:
				appLogger.Info("HotScoreCleaner stopped by Stop")
				return
			case <-ticker.C:
				if err := c.cleanupOnce(ctx); err != nil {
					appLogger.Errorf("HotScoreCleaner cleanup failed: %v", err)
				}
			}
		}
	}()
}

// Stop 优雅停止。
func (c *HotScoreCleaner) Stop() {
	c.stopOnce.Do(func() {
		close(c.stopCh)
	})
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
