package cache

import "fmt"

const (
	// VideoLikeUsersKey 点赞某视频的用户集合，key 后缀为 video_id。
	// 用于幂等去重和“我是否点过赞”。它只是 MySQL 的缓存：丢了（过期、被淘汰、Redis 重启）可以从 MySQL 重建（s06）。
	VideoLikeUsersKey = "video:like:users:%d"
	// UserLikeVideosKey 某用户点赞的视频有序集合，key 后缀为 user_id，成员是 video_id。
	// score = 点赞时间毫秒时间戳，用于按时间倒序分页查询。
	UserLikeVideosKey = "user:like:videos:%d"
	// LikeCountKey 维护各视频当前应展示的 like_count 总值（聚合缓存，加速读）。
	LikeCountKey = "video:like:count"
	// LikeDirtyKey 记录有待 flush 到 MySQL 的视频 ID。
	LikeDirtyKey = "video:like:dirty"
	// VideoLikeOpsKey 某视频还没落库的点赞变更，hash：user_id → "1"（点赞）/ "0"（取消）。
	// syncer 只把这里记录的变更写进 MySQL，不再拿整个 Redis 集合去覆盖 MySQL（s06）。没有 TTL。
	VideoLikeOpsKey = "video:like:ops:%d"
	// VideoLikeInflightKey syncer 正在落库的那一批变更。落库成功才删除；进程中途崩溃，下一轮接着处理。
	VideoLikeInflightKey = "video:like:ops:inflight:%d"

	// VideoFavoriteUsersKey 收藏某视频的用户集合。
	VideoFavoriteUsersKey = "video:favorite:users:%d"
	// UserFavoriteVideosKey 某用户收藏的视频有序集合。
	UserFavoriteVideosKey = "user:favorite:videos:%d"
	// FavoriteCountKey 维护各视频当前 favorite_count 总值。
	FavoriteCountKey = "video:favorite:count"
	// FavoriteDirtyKey 记录有待 flush 的收藏视频 ID。
	FavoriteDirtyKey = "video:favorite:dirty"
	// VideoFavoriteOpsKey / VideoFavoriteInflightKey 同点赞。
	VideoFavoriteOpsKey      = "video:favorite:ops:%d"
	VideoFavoriteInflightKey = "video:favorite:ops:inflight:%d"

	// likeKeyTTLSeconds 关系集合、用户列表、计数缓存的过期时间：30 天。变更记录（ops）不设 TTL。
	likeKeyTTLSeconds = 30 * 24 * 60 * 60

	// userListCap 从 MySQL 重建“我的点赞/收藏”列表时最多取多少条。
	userListCap = 1000
)

func fmtKey(format string, id int64) string {
	return fmt.Sprintf(format, id)
}
