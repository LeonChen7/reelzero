package reposity

import (
	"context"
	"strconv"
	"time"

	"github.com/zeromicro/go-zero/core/stores/redis"
)

const (
	// feedSeenKeyPrefix 用户曝光记录 Redis Key 前缀。
	feedSeenKeyPrefix = "feed:seen:"
)

// FeedSeenRepo 用户曝光记录仓库，基于 Redis ZSet 实现。
// member = video_id，score = 曝光时间戳(UnixMilli)，支持按时间淘汰和容量控制。
type FeedSeenRepo struct {
	rdb     *redis.Redis
	ttl     time.Duration
	maxSize int
}

const (
	defaultSeenTTL     = 7 * 24 * time.Hour
	defaultSeenMaxSize = 5000
)

// NewFeedSeenRepo 创建曝光记录仓库。
func NewFeedSeenRepo(rdb *redis.Redis) *FeedSeenRepo {
	return &FeedSeenRepo{rdb: rdb, ttl: defaultSeenTTL, maxSize: defaultSeenMaxSize}
}

// SetLimits 设置保留时长和容量（来自配置的 Recommend.SeenTTL / SeenMaxSize），非正数表示沿用默认值。
func (r *FeedSeenRepo) SetLimits(ttl time.Duration, maxSize int) {
	if ttl > 0 {
		r.ttl = ttl
	}
	if maxSize > 0 {
		r.maxSize = maxSize
	}
}

// seenKey 构造用户曝光记录 Key。
func seenKey(userID int64) string {
	return feedSeenKeyPrefix + strconv.FormatInt(userID, 10)
}

// SeenAmong 返回 videoIDs 中已经曝光过的那些（s09）。
//
// 修复前推荐对每个候选单独调一次 ZSCORE（IsSeen），一页 20 条、三路各召回 60 个，就是上百次往返。
// 这里用一个 pipeline 把所有 ZSCORE 一次发出去，一次往返。Redis 6.2 有 ZMSCORE 可以一条命令做完，
// go-zero 的封装没有提供，pipeline 在效果上一样。
// Redis 出错时返回错误，由调用方决定降级为“当作都没看过”。
func (r *FeedSeenRepo) SeenAmong(ctx context.Context, userID int64, videoIDs []int64) (map[int64]bool, error) {
	seen := make(map[int64]bool)
	if r.rdb == nil || userID <= 0 || len(videoIDs) == 0 {
		return seen, nil
	}
	key := seenKey(userID)
	cmds := make([]interface{ Err() error }, len(videoIDs))
	err := r.rdb.Pipelined(func(pipe redis.Pipeliner) error {
		for i, id := range videoIDs {
			cmds[i] = pipe.ZScore(ctx, key, strconv.FormatInt(id, 10))
		}
		return nil
	})
	// 成员不存在时 ZSCORE 返回 nil，pipeline 会把它当成错误（redis.Nil）报上来，这不是故障
	if err != nil && err != redis.Nil {
		return nil, err
	}
	for i, cmd := range cmds {
		if cmd.Err() == nil {
			seen[videoIDs[i]] = true
		} else if cmd.Err() != redis.Nil {
			return nil, cmd.Err()
		}
	}
	return seen, nil
}

// MarkSeen 批量标记视频为用户已曝光，并在同一个 pipeline 里按时长和容量裁剪、刷新过期时间（s09）。
//
// 修复前有一个 Cleanup 方法做裁剪，但没有任何地方调用它，配置里的 SeenTTL、SeenMaxSize 也没人读：
// 曝光记录只增不减、永不过期。推荐把看过的视频都排除掉，看过的越来越多，能推荐的越来越少。
func (r *FeedSeenRepo) MarkSeen(ctx context.Context, userID int64, videoIDs []int64) error {
	if r.rdb == nil || userID <= 0 || len(videoIDs) == 0 {
		return nil
	}

	key := seenKey(userID)
	now := time.Now()
	score := float64(now.UnixMilli())

	// 批量写入时清理重复 video_id
	seen := make(map[int64]struct{}, len(videoIDs))
	members := make([]redis.Z, 0, len(videoIDs))
	for _, vid := range videoIDs {
		if vid <= 0 {
			continue
		}
		if _, ok := seen[vid]; ok {
			continue
		}
		seen[vid] = struct{}{}
		members = append(members, redis.Z{
			Score:  score,
			Member: strconv.FormatInt(vid, 10),
		})
	}

	if len(members) == 0 {
		return nil
	}

	return r.rdb.Pipelined(func(pipe redis.Pipeliner) error {
		for _, m := range members {
			pipe.ZAdd(ctx, key, m)
		}
		// 超过保留时长的删掉，再只留最新的 maxSize 条（rank 按 score 升序，最旧的在前面）
		pipe.ZRemRangeByScore(ctx, key, "-inf", strconv.FormatInt(now.Add(-r.ttl).UnixMilli(), 10))
		pipe.ZRemRangeByRank(ctx, key, 0, int64(-r.maxSize-1))
		// 整个 key 也设上过期时间：长期不来的用户，记录整体消失，在 volatile-lru 下也可以被淘汰
		pipe.Expire(ctx, key, r.ttl)
		return nil
	})
}
