package domain

import (
	"context"
	"go_zero-tiktok/pkg/contract"
)

type ICommentRepo interface {
	CreateCommentFromParams(ctx context.Context, commentID, userID, videoID int64, content string, parentCommentID int64) error
	// DeleteCommentByID 删除评论，返回该评论所属 video_id。
	DeleteCommentByID(ctx context.Context, commentID int64, userID int64) (int64, error)
	GetCommentsByVideoID(ctx context.Context, videoID int64, pageNumber, pageSize int32) ([]types.CommentBaseinfo, int64, error)
	LikeComment(ctx context.Context, commentID int64, userID int64, likeType int32) error
	CommentParentComment(ctx context.Context, userID int64, commentText string, parentCommentID int64) (int64, error)
}

type IVideoInteractionRepo interface {
	LikeVideo(ctx context.Context, userID, videoID int64) error
	CancelLikeVideo(ctx context.Context, userID, videoID int64) error
	GetLikedVideoIDsByUserID(ctx context.Context, userID int64, pageNumber, pageSize int32) ([]int64, int64, error)
	FavoriteVideo(ctx context.Context, userID, videoID int64) error
	CancelFavoriteVideo(ctx context.Context, userID, videoID int64) error
	GetFavoritedVideoIDsByUserID(ctx context.Context, userID int64, pageNumber, pageSize int32) ([]int64, int64, error)
	// 以下供后台 syncer 批量落库、以及 Redis 数据丢失后重建使用。
	GetLikeUserIDsByVideoID(ctx context.Context, videoID int64) ([]int64, error)
	BatchAddLikeInteractions(ctx context.Context, videoID int64, userIDs []int64) error
	BatchRemoveLikeInteractions(ctx context.Context, videoID int64, userIDs []int64) error
	GetFavoriteUserIDsByVideoID(ctx context.Context, videoID int64) ([]int64, error)
	BatchAddFavoriteInteractions(ctx context.Context, videoID int64, userIDs []int64) error
	BatchRemoveFavoriteInteractions(ctx context.Context, videoID int64, userIDs []int64) error
	// CountLikesByVideoID / CountFavoritesByVideoID 以 MySQL 为准的计数（s06）。
	CountLikesByVideoID(ctx context.Context, videoID int64) (int64, error)
	CountFavoritesByVideoID(ctx context.Context, videoID int64) (int64, error)
	// GetRecentLikedVideoIDs / GetRecentFavoritedVideoIDs 用户最近的点赞/收藏，新的在前（重建 Redis 列表用）。
	GetRecentLikedVideoIDs(ctx context.Context, userID int64, limit int) ([]int64, error)
	GetRecentFavoritedVideoIDs(ctx context.Context, userID int64, limit int) ([]int64, error)
	// ApplyLikeEvent 事务内应用点赞/取消点赞事件（Kafka 消费者落库用）。
	// action 取值与 interaction.LikeAction 一致："like" / "cancel" / "favorite" / "cancel_favorite"。
	ApplyLikeEvent(ctx context.Context, action string, userID, videoID int64) error
}

type IPopularRepo interface {
	CreatePopularVideo(ctx context.Context, videoID int64) error
	IncreaseVideoVisitCount(ctx context.Context, videoID int64, delta int64) error
	UpdateVideoLikeCount(ctx context.Context, videoID int64, delta int64) error
	UpdateVideoFavoriteCount(ctx context.Context, videoID int64, delta int64) error
	UpdateVideoCommentCount(ctx context.Context, videoID int64, delta int64) error
	GetPopularVideoIDsByVisitCount(ctx context.Context, pageNum, pageSize int32) ([]types.VideoPopular, int64, error)
	// SetLikeCount 直接设置视频 like_count（syncer 落库后写入 MySQL 统计出的条数）。
	SetLikeCount(ctx context.Context, videoID int64, count int64) error
	// SetFavoriteCount 直接设置视频 favorite_count（syncer 落库后写入 MySQL 统计出的条数）。
	SetFavoriteCount(ctx context.Context, videoID int64, count int64) error
	// GetLikeCounts 批量查询视频 like_count，用于 Redis 未命中时回源。
	GetLikeCounts(ctx context.Context, videoIDs []int64) (map[int64]int64, error)
	// GetFavoriteCounts 批量查询视频 favorite_count。
	GetFavoriteCounts(ctx context.Context, videoIDs []int64) (map[int64]int64, error)
	// GetCommentCounts 批量查询视频 comment_count。
	GetCommentCounts(ctx context.Context, videoIDs []int64) (map[int64]int64, error)
}
