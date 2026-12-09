package worker

import (
	"context"
	"sync"
	"time"

	"go_zero-tiktok/app/interaction/rpc/internal/domain"
	"go_zero-tiktok/app/interaction/rpc/internal/domain/cache"
	appLogger "go_zero-tiktok/pkg/logger"
)

const (
	defaultSyncInterval = 5 * time.Second
	defaultBatchSize    = 100
)

// LikeCountSyncer 后台定时器：把请求路径记录在 Redis 里的点赞/收藏变更批量写进 MySQL，再用 MySQL 的统计结果校正计数缓存。
// MySQL 是事实来源，Redis 是写缓冲加读缓存（s06 之前反过来，见 syncVideo 的注释）。
type LikeCountSyncer struct {
	cache           *cache.LikeCountCache
	interactionRepo domain.IVideoInteractionRepo
	popularRepo     domain.IPopularRepo

	interval  time.Duration
	batchSize int

	stopOnce sync.Once
	stopCh   chan struct{}
}

// SyncerOption 配置函数。
type SyncerOption func(*LikeCountSyncer)

func WithSyncInterval(d time.Duration) SyncerOption {
	return func(s *LikeCountSyncer) { s.interval = d }
}

func WithBatchSize(n int) SyncerOption {
	return func(s *LikeCountSyncer) { s.batchSize = n }
}

// NewLikeCountSyncer 创建 syncer。
func NewLikeCountSyncer(
	likeCache *cache.LikeCountCache,
	interactionRepo domain.IVideoInteractionRepo,
	popularRepo domain.IPopularRepo,
	opts ...SyncerOption,
) *LikeCountSyncer {
	s := &LikeCountSyncer{
		cache:           likeCache,
		interactionRepo: interactionRepo,
		popularRepo:     popularRepo,
		interval:        defaultSyncInterval,
		batchSize:       defaultBatchSize,
		stopCh:          make(chan struct{}),
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Start 启动后台定时同步循环。
func (s *LikeCountSyncer) Start(ctx context.Context) {
	appLogger.Info("LikeCountSyncer starting")
	syncerInterval.Set(s.interval.Seconds())
	go func() {
		ticker := time.NewTicker(s.interval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				appLogger.Infof("LikeCountSyncer stopped: %v", ctx.Err())
				return
			case <-s.stopCh:
				appLogger.Info("LikeCountSyncer stopped by Stop")
				return
			case <-ticker.C:
				if err := s.syncOnce(ctx); err != nil {
					appLogger.Errorf("LikeCountSyncer sync failed: %v", err)
				}
				syncerLastRun.Set(float64(time.Now().Unix()))
			}
		}
	}()
}

// Stop 优雅停止。
func (s *LikeCountSyncer) Stop() {
	s.stopOnce.Do(func() {
		close(s.stopCh)
	})
}

// syncOnce 执行一次批量同步，分别处理点赞与收藏。
func (s *LikeCountSyncer) syncOnce(ctx context.Context) error {
	if s.cache == nil {
		return nil
	}
	for _, k := range s.kinds() {
		videoIDs, err := s.cache.PeekDirtyVideos(ctx, k.rel, s.batchSize)
		if err != nil {
			return err
		}
		for _, videoID := range videoIDs {
			if err := s.syncVideo(ctx, k, videoID); err != nil {
				// 不清脏标记、不删 inflight：下一轮会再处理同一批变更
				appLogger.Errorf("sync %s of video %d failed, will retry: %v", k.rel.Name(), videoID, err)
				continue
			}
			syncerFlushed.Inc(k.rel.Name())
		}
	}
	return nil
}

// kind 把一种关系在 Redis 侧（cache.Relation）和 MySQL 侧的操作配成一组。
type kind struct {
	rel         cache.Relation
	batchAdd    func(ctx context.Context, videoID int64, userIDs []int64) error
	batchRemove func(ctx context.Context, videoID int64, userIDs []int64) error
	count       func(ctx context.Context, videoID int64) (int64, error)
	setDBCount  func(ctx context.Context, videoID int64, count int64) error
}

func (s *LikeCountSyncer) kinds() []kind {
	return []kind{
		{
			rel:         cache.Like,
			batchAdd:    s.interactionRepo.BatchAddLikeInteractions,
			batchRemove: s.interactionRepo.BatchRemoveLikeInteractions,
			count:       s.interactionRepo.CountLikesByVideoID,
			setDBCount:  s.popularRepo.SetLikeCount,
		},
		{
			rel:         cache.Favorite,
			batchAdd:    s.interactionRepo.BatchAddFavoriteInteractions,
			batchRemove: s.interactionRepo.BatchRemoveFavoriteInteractions,
			count:       s.interactionRepo.CountFavoritesByVideoID,
			setDBCount:  s.popularRepo.SetFavoriteCount,
		},
	}
}

// syncVideo 把一个视频的待落库变更写进 MySQL，再以 MySQL 为准对齐计数。
//
// 修复前是“读出整个 Redis 集合和整个 MySQL 集合，Redis 有 MySQL 没有就插，MySQL 有 Redis 没有就删”。
// 这等于把 Redis 当成事实来源：Redis 里的集合一旦过期或丢失，MySQL 里的历史点赞会被当成“多出来的”全部删掉。
// 现在只回放请求路径记录下来的变更（谁点了、谁取消了），没有记录的关系一律不动（s06）。
func (s *LikeCountSyncer) syncVideo(ctx context.Context, k kind, videoID int64) error {
	adds, removes, err := s.cache.TakePendingOps(ctx, k.rel, videoID)
	if err != nil {
		return err
	}
	if err := k.batchAdd(ctx, videoID, adds); err != nil {
		return err
	}
	if err := k.batchRemove(ctx, videoID, removes); err != nil {
		return err
	}

	count, err := k.count(ctx, videoID)
	if err != nil {
		return err
	}
	if err := k.setDBCount(ctx, videoID, count); err != nil {
		// video_stat 里没有这个视频（比如发布时没建统计行）：关系已经落库，计数下次再对齐
		appLogger.Errorf("set %s_count failed, video_id=%d count=%d: %v", k.rel.Name(), videoID, count, err)
	}
	return s.cache.FinishSync(ctx, k.rel, videoID, count)
}
