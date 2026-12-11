package cache

import (
	"context"

	"github.com/zeromicro/go-zero/core/stores/redis"
	"github.com/zeromicro/go-zero/core/syncx"
)

// LikeCountCache 点赞/收藏的 Redis 缓存：关系集合、用户列表、计数、待落库变更和脏标记。
// 具体实现在 relation.go，这里和 favorite_count_cache.go 只是按关系类型包一层，保持调用方不变。
type LikeCountCache struct {
	rdb *redis.Redis
	src Source
	// rebuild 合并同一个 key 的并发重建：缓存刚过期时，几百个请求会同时发现集合不在，
	// 不合并的话每个请求都去 MySQL 把这个视频的全部点赞用户读一遍（缓存击穿）。
	rebuild syncx.SingleFlight
}

// NewLikeCountCache src 是 Redis 数据丢失后用来重建的 MySQL 仓储；传 nil 表示不重建（只在测试里这么用）。
func NewLikeCountCache(rdb *redis.Redis, src Source) *LikeCountCache {
	return &LikeCountCache{rdb: rdb, src: src, rebuild: syncx.NewSingleFlight()}
}

// LikeVideo 返回 true 表示是新点赞；false 表示已经点过赞（幂等）。
func (c *LikeCountCache) LikeVideo(ctx context.Context, userID, videoID int64) (bool, error) {
	return c.Apply(ctx, Like, true, userID, videoID)
}

// CancelLikeVideo 返回 true 表示取消成功；false 表示原本未点赞。
func (c *LikeCountCache) CancelLikeVideo(ctx context.Context, userID, videoID int64) (bool, error) {
	return c.Apply(ctx, Like, false, userID, videoID)
}

// IsLiked 查询用户是否点赞某视频。
func (c *LikeCountCache) IsLiked(ctx context.Context, userID, videoID int64) (bool, error) {
	return c.IsMember(ctx, Like, userID, videoID)
}

// AreLiked 批量查询用户是否点赞了这些视频（一次往返）。
func (c *LikeCountCache) AreLiked(ctx context.Context, userID int64, videoIDs []int64) (map[int64]bool, error) {
	return c.IsMembers(ctx, Like, userID, videoIDs)
}

// GetLikedVideoIDs 分页获取用户点赞的视频 ID 列表（按点赞时间倒序）。
func (c *LikeCountCache) GetLikedVideoIDs(ctx context.Context, userID int64, pageNum, pageSize int32) ([]int64, int64, error) {
	return c.UserVideoIDs(ctx, Like, userID, pageNum, pageSize)
}

// GetLikeCounts 批量获取视频 like_count：命中缓存的计数、未命中的视频 ID。
func (c *LikeCountCache) GetLikeCounts(ctx context.Context, videoIDs []int64) (map[int64]int64, []int64, error) {
	return c.Counts(ctx, Like, videoIDs)
}

// SetLikeCounts 批量写入计数缓存（通常由 MySQL 回源后调用）。
func (c *LikeCountCache) SetLikeCounts(ctx context.Context, counts map[int64]int64) error {
	return c.SetCounts(ctx, Like, counts)
}

// MarkVideoLikeDirty 把视频加入点赞脏集合。
func (c *LikeCountCache) MarkVideoLikeDirty(ctx context.Context, videoID int64) error {
	return c.MarkDirty(ctx, Like, videoID)
}
