package cache

import "context"

// 收藏的包装方法，实现与点赞共用（relation.go）。

// FavoriteVideo 返回 true 表示是新收藏；false 表示已经收藏过（幂等）。
func (c *LikeCountCache) FavoriteVideo(ctx context.Context, userID, videoID int64) (bool, error) {
	return c.Apply(ctx, Favorite, true, userID, videoID)
}

// CancelFavoriteVideo 返回 true 表示取消成功；false 表示原本未收藏。
func (c *LikeCountCache) CancelFavoriteVideo(ctx context.Context, userID, videoID int64) (bool, error) {
	return c.Apply(ctx, Favorite, false, userID, videoID)
}

// AreFavorited 批量查询用户是否收藏了这些视频（一次往返）。
func (c *LikeCountCache) AreFavorited(ctx context.Context, userID int64, videoIDs []int64) (map[int64]bool, error) {
	return c.IsMembers(ctx, Favorite, userID, videoIDs)
}

// IsFavorited 查询用户是否收藏某视频。
func (c *LikeCountCache) IsFavorited(ctx context.Context, userID, videoID int64) (bool, error) {
	return c.IsMember(ctx, Favorite, userID, videoID)
}

// GetFavoritedVideoIDs 分页获取用户收藏的视频 ID 列表（按收藏时间倒序）。
func (c *LikeCountCache) GetFavoritedVideoIDs(ctx context.Context, userID int64, pageNum, pageSize int32) ([]int64, int64, error) {
	return c.UserVideoIDs(ctx, Favorite, userID, pageNum, pageSize)
}

// GetFavoriteCounts 批量获取视频 favorite_count。
func (c *LikeCountCache) GetFavoriteCounts(ctx context.Context, videoIDs []int64) (map[int64]int64, []int64, error) {
	return c.Counts(ctx, Favorite, videoIDs)
}

// SetFavoriteCounts 批量写入收藏计数缓存。
func (c *LikeCountCache) SetFavoriteCounts(ctx context.Context, counts map[int64]int64) error {
	return c.SetCounts(ctx, Favorite, counts)
}

// MarkVideoFavoriteDirty 把视频加入收藏脏集合。
func (c *LikeCountCache) MarkVideoFavoriteDirty(ctx context.Context, videoID int64) error {
	return c.MarkDirty(ctx, Favorite, videoID)
}
