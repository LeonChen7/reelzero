package worker

import (
	"context"
	"fmt"
	"time"

	"go_zero-tiktok/app/interaction/rpc/internal/domain"
	"go_zero-tiktok/app/interaction/rpc/internal/domain/cache"
	appLogger "go_zero-tiktok/pkg/logger"
	"go_zero-tiktok/pkg/periodic"
)

const (
	defaultSyncInterval = 5 * time.Second
	defaultBatchSize    = 100
)

// LikeCountSyncer 后台定时器：把请求路径记录在 Redis 里的点赞/收藏变更批量写进 MySQL，再用 MySQL 的统计结果校正计数缓存。
// MySQL 是事实来源，Redis 是写缓冲加读缓存（见 syncVideo 的注释）。
type LikeCountSyncer struct {
	cache           *cache.LikeCountCache
	interactionRepo domain.IVideoInteractionRepo
	popularRepo     domain.IPopularRepo

	interval  time.Duration
	batchSize int

	locker periodic.Locker
	runner *periodic.Runner
}

// SyncerOption 配置函数。
type SyncerOption func(*LikeCountSyncer)

func WithSyncInterval(d time.Duration) SyncerOption {
	return func(s *LikeCountSyncer) { s.interval = d }
}

// WithSyncLocker 多副本部署时，同一时间只让一个副本同步。
// 不加锁结果也是对的（inflight + 幂等写入），加锁是为了不让每个副本都把同一批变更写一遍。
func WithSyncLocker(l periodic.Locker) SyncerOption {
	return func(s *LikeCountSyncer) { s.locker = l }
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
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Start 启动后台定时同步循环。
func (s *LikeCountSyncer) Start(ctx context.Context) {
	syncerInterval.Set(s.interval.Seconds())
	opts := []periodic.Option{}
	if s.locker != nil {
		opts = append(opts, periodic.WithLocker(s.locker))
	}
	s.runner = periodic.Start(ctx, "LikeCountSyncer", s.interval, func(ctx context.Context) error {
		err := s.syncOnce(ctx) // 出错由 periodic 记日志、计入 reelzero_worker_runs_total
		syncerLastRun.Set(float64(time.Now().Unix()))
		return err
	}, opts...)
}

// Stop 停止，并等正在进行的这一轮同步结束（宽限期见 periodic.DefaultStopGrace）。
// 被取消的那一轮：变更还在 inflight 里，下次启动会接着处理，不会丢。
func (s *LikeCountSyncer) Stop() {
	if s.runner != nil {
		s.runner.Stop(periodic.DefaultStopGrace)
	}
}

// syncOnce 执行一次批量同步，分别处理点赞与收藏。
// 某个视频失败不影响同一轮的其他视频，但这一轮要返回错误：
// 只打日志的话 periodic 会记成 ok，WorkerFailing / WorkerStale 永远不会响，积压只能靠人看日志发现。
func (s *LikeCountSyncer) syncOnce(ctx context.Context) error {
	if s.cache == nil {
		return nil
	}
	var (
		failed   int
		firstErr error
	)
	for _, k := range s.kinds() {
		videoIDs, err := s.cache.PeekDirtyVideos(ctx, k.rel, s.batchSize)
		if err != nil {
			return err
		}
		for _, videoID := range videoIDs {
			if err := s.syncVideo(ctx, k, videoID); err != nil {
				// 不清脏标记、不删 inflight：下一轮会再处理同一批变更
				appLogger.Errorf("sync %s of video %d failed, will retry: %v", k.rel.Name(), videoID, err)
				syncerFailed.Inc(k.rel.Name())
				failed++
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			syncerFlushed.Inc(k.rel.Name())
		}
		if n, err := s.cache.DirtyCount(ctx, k.rel); err == nil {
			syncerBacklog.Set(float64(n), k.rel.Name())
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d video(s) failed to sync, first error: %w", failed, firstErr)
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
// 只回放请求路径记录下来的变更（谁点了、谁取消了），没有记录的关系一律不动。
// 不能拿整个 Redis 集合和 MySQL 做差集再增删：那等于把 Redis 当成事实来源，
// Redis 里的集合一旦过期或丢失，MySQL 里的历史点赞会被当成“多出来的”全部删掉。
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
