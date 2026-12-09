package reposity

import (
	"context"
	"math"
	"sort"
	"strconv"
	"time"

	"github.com/zeromicro/go-zero/core/stores/redis"

	"go_zero-tiktok/pkg/contract" // package types
)

const (
	// feedGlobalKey 全站 Feed 候选池：member=video_id, score=发布时间戳(UnixMilli)
	feedGlobalKey = "feed:global"
	// feedRetention 候选池保留窗口，超出该窗口的视频自动裁剪，退出分发。
	feedRetention = 7 * 24 * time.Hour
	// hotVideosKey 全站热门视频有序集合：member=video_id, score=热度分（放大 1000 倍）
	hotVideosKey = "hot:videos"
	// hotVideosActivityKey 视频最后活跃时间索引：member=video_id, score=活跃时间戳(UnixMilli)
	hotVideosActivityKey = "hot:videos:activity"
	// inboxCap 每个收件箱最多保留的条数：只留最新的，旧的由 MySQL 兜底（s08）。
	// 修复前收件箱只增不减，又没有 TTL，在 volatile-lru 下永远不会被淘汰。
	inboxCap = 500
	// tieFetchLimit 同一个 score 上最多取多少个成员做精断。同一毫秒发布的视频不会有这么多；
	// 热度分同分的可能多一些，超过时这一页会少几条，但不会重复或越过游标。
	tieFetchLimit = 1000
)

// FeedRepo 全站 Feed 候选池 + 关注流收件箱数据访问层。
//
// 设计原则：Redis 只存"有序 video_id 索引"，视频详情永远以 MySQL 为准（索引+水合模式）。
// 这样详情变更只需改 MySQL，索引永远是一份有序 id 列表，无双写不一致。
type FeedRepo struct {
	rdb *redis.Redis
}

// NewFeedRepo 构建候选池仓储。
func NewFeedRepo(rdb *redis.Redis) *FeedRepo {
	return &FeedRepo{rdb: rdb}
}

// inboxKey 用户关注流收件箱：member=video_id, score=发布时间戳(UnixMilli)。
// 仅存"关注的人发布的视频"，写入时机为发视频扇出（fanout on publish）。
func inboxKey(uid int64) string {
	return "feed:inbox:" + strconv.FormatInt(uid, 10)
}

// AddToGlobalPool 发布成功后写入候选池，并顺手裁剪过期成员（保留最近 feedRetention）。
// 写失败仅返回错误，由调用方决定是否阻断主流程（设计上不应阻断发布）。
func (r *FeedRepo) AddToGlobalPool(ctx context.Context, videoID int64, publishAt time.Time) error {
	score := publishAt.UnixMilli()
	cutoff := time.Now().Add(-feedRetention).UnixMilli()

	// 先写入新成员，再裁剪窗口外成员（O(logN)，无需额外定时任务）
	if _, err := r.rdb.ZaddCtx(ctx, feedGlobalKey, score, strconv.FormatInt(videoID, 10)); err != nil {
		return err
	}
	_, err := r.rdb.ZremrangebyscoreCtx(ctx, feedGlobalKey, 0, cutoff)
	return err
}

// AddToUserInbox 扇出：将视频写入单个用户的收件箱 feed:inbox:{uid}。
func (r *FeedRepo) AddToUserInbox(ctx context.Context, uid, videoID int64, publishAt time.Time) error {
	_, err := r.rdb.ZaddCtx(ctx, inboxKey(uid), publishAt.UnixMilli(), strconv.FormatInt(videoID, 10))
	return err
}

// FanoutInbox 批量扇出：将视频一次性写入多个用户的收件箱（pipeline 合并 RTT）。
// 扇出属于"尽力而为"——调用方通常选择失败仅记日志、不阻断发布主流程。
func (r *FeedRepo) FanoutInbox(ctx context.Context, videoID int64, userIDs []int64, publishAt time.Time) error {
	if len(userIDs) == 0 {
		return nil
	}
	score := float64(publishAt.UnixMilli())
	member := strconv.FormatInt(videoID, 10)

	err := r.rdb.Pipelined(func(pipe redis.Pipeliner) error {
		for _, uid := range userIDs {
			key := inboxKey(uid)
			pipe.ZAdd(ctx, key, redis.Z{Score: score, Member: member})
			// 只保留最新的 inboxCap 条（rank 按 score 升序，删掉最旧的那些）
			pipe.ZRemRangeByRank(ctx, key, 0, -inboxCap-1)
		}
		return nil
	})
	return err
}

// AddToInbox 把若干视频写进一个用户的收件箱（关注时回填用），同样只保留最新的 inboxCap 条（s08）。
func (r *FeedRepo) AddToInbox(ctx context.Context, uid int64, videos []types.FeedIndex) error {
	if len(videos) == 0 {
		return nil
	}
	key := inboxKey(uid)
	return r.rdb.Pipelined(func(pipe redis.Pipeliner) error {
		for _, v := range videos {
			pipe.ZAdd(ctx, key, redis.Z{Score: float64(v.Score), Member: strconv.FormatInt(v.VideoID, 10)})
		}
		pipe.ZRemRangeByRank(ctx, key, 0, -inboxCap-1)
		return nil
	})
}

// RemoveFromInbox 从一个用户的收件箱删掉若干视频（取关时清理用）。不存在的成员会被忽略（s08）。
func (r *FeedRepo) RemoveFromInbox(ctx context.Context, uid int64, videoIDs []int64) error {
	if len(videoIDs) == 0 {
		return nil
	}
	members := make([]any, 0, len(videoIDs))
	for _, id := range videoIDs {
		members = append(members, strconv.FormatInt(id, 10))
	}
	_, err := r.rdb.ZremCtx(ctx, inboxKey(uid), members...)
	return err
}

// GetGlobalPool 从候选池取比游标 (beforeMs, beforeID) 更早的视频，按 (score, video_id) 倒序。
// beforeMs、beforeID 都为 0 表示第一页。
func (r *FeedRepo) GetGlobalPool(ctx context.Context, beforeMs, beforeID int64, limit int) ([]types.FeedIndex, error) {
	return r.pageBefore(ctx, feedGlobalKey, beforeMs, beforeID, limit)
}

// GetUserInbox 从用户收件箱取比游标更早的视频，按 (score, video_id) 倒序。
func (r *FeedRepo) GetUserInbox(ctx context.Context, uid, beforeMs, beforeID int64, limit int) ([]types.FeedIndex, error) {
	return r.pageBefore(ctx, inboxKey(uid), beforeMs, beforeID, limit)
}

// pageBefore 游标分页：返回 (score, id) 严格小于 (beforeScore, beforeID) 的前 limit 个成员，按 (score, id) 倒序（s08）。
//
// 修复前是 ZREVRANGEBYSCORE key +inf (lastTimeMs+1)，取的是比游标**更新**的视频：
// 第二页拿到的还是第一页那几条，关注流和最新流翻不到第二页。
//
// 分两段取：
//  1. 和游标同分的成员（同一毫秒发布的视频、同一热度分的视频），只保留 id 比游标小的；
//  2. score 严格小于游标的成员，取 limit 个。
//
// 两段按 (score, id) 倒序合并后截断。score 都是整数（毫秒时间戳、放大 1000 倍的热度分），所以“严格小于”就是 <= score-1。
// 这和 MySQL 兜底的 WHERE (created_at, video_id) < (?, ?) 是同一个比较，两边翻页的结果首尾相接。
func (r *FeedRepo) pageBefore(ctx context.Context, key string, beforeScore, beforeID int64, limit int) ([]types.FeedIndex, error) {
	if limit <= 0 {
		return nil, nil
	}
	if beforeScore == 0 && beforeID == 0 {
		first, err := r.topAtMost(ctx, key, math.MaxInt64, limit)
		if err != nil {
			return nil, err
		}
		return cut(sortByScoreThenID(first), limit), nil
	}

	ties, err := r.rdb.ZrevrangebyscoreWithScoresAndLimitCtx(ctx, key, beforeScore, beforeScore, 0, tieFetchLimit)
	if err != nil {
		return nil, err
	}
	older, err := r.topAtMost(ctx, key, beforeScore-1, limit)
	if err != nil {
		return nil, err
	}

	result := make([]types.FeedIndex, 0, len(ties)+len(older))
	for _, idx := range r.pairsToIndexes(ties) {
		if idx.VideoID < beforeID {
			result = append(result, idx)
		}
	}
	result = append(result, older...)
	return cut(sortByScoreThenID(result), limit), nil
}

// topAtMost 取 score <= maxScore 的前 limit 个成员（go-zero 的参数是 start=min, stop=max）。
// 第 limit 个成员所在的同分组可能被 LIMIT 从中间切开，而 Redis 对同分成员按字符串字典序排，
// 切下来的不一定是数值最大的那几个。所以把这个边界分组整组取回，交给调用方按数值排序后再截断。
func (r *FeedRepo) topAtMost(ctx context.Context, key string, maxScore int64, limit int) ([]types.FeedIndex, error) {
	pairs, err := r.rdb.ZrevrangebyscoreWithScoresAndLimitCtx(ctx, key, math.MinInt64, maxScore, 0, limit)
	if err != nil {
		return nil, err
	}
	idx := r.pairsToIndexes(pairs)
	if len(idx) < limit {
		return idx, nil
	}
	edge := idx[len(idx)-1].Score
	group, err := r.rdb.ZrevrangebyscoreWithScoresAndLimitCtx(ctx, key, edge, edge, 0, tieFetchLimit)
	if err != nil {
		return nil, err
	}
	kept := make([]types.FeedIndex, 0, len(idx)+len(group))
	for _, x := range idx {
		if x.Score > edge {
			kept = append(kept, x)
		}
	}
	return append(kept, r.pairsToIndexes(group)...), nil
}

func cut(xs []types.FeedIndex, limit int) []types.FeedIndex {
	if len(xs) > limit {
		return xs[:limit]
	}
	return xs
}

// sortByScoreThenID 按 (score, video_id) 倒序排。Redis 对同分成员按字符串字典序排，
// 位数不同的 ID 字典序和数值序不一致，所以要在这里按数值重排一次。
func sortByScoreThenID(xs []types.FeedIndex) []types.FeedIndex {
	sort.SliceStable(xs, func(i, j int) bool {
		if xs[i].Score != xs[j].Score {
			return xs[i].Score > xs[j].Score
		}
		return xs[i].VideoID > xs[j].VideoID
	})
	return xs
}

// RemoveFromGlobalPool 从候选池移除视频（下架/删除时调用，当前项目无删除逻辑，预留）。
func (r *FeedRepo) RemoveFromGlobalPool(ctx context.Context, videoID int64) error {
	_, err := r.rdb.ZremCtx(ctx, feedGlobalKey, strconv.FormatInt(videoID, 10))
	return err
}

// PoolLen 返回候选池当前成员数（用于监控/验收）。
func (r *FeedRepo) PoolLen(ctx context.Context) (int64, error) {
	n, err := r.rdb.ZcardCtx(ctx, feedGlobalKey)
	return int64(n), err
}

// RefreshHotScore 覆盖更新视频热度分与最后活跃时间。
func (r *FeedRepo) RefreshHotScore(ctx context.Context, videoID int64, score int64, activeAt time.Time) error {
	if videoID == 0 {
		return nil
	}
	member := strconv.FormatInt(videoID, 10)
	activeTs := activeAt.UnixMilli()

	return r.rdb.Pipelined(func(pipe redis.Pipeliner) error {
		pipe.ZAdd(ctx, hotVideosKey, redis.Z{Score: float64(score), Member: member})
		pipe.ZAdd(ctx, hotVideosActivityKey, redis.Z{Score: float64(activeTs), Member: member})
		return nil
	})
}

// CleanupExpiredHotVideos 清理超过 cutoffMs 未活跃的成员，并裁剪保留 Top keepTopN。
func (r *FeedRepo) CleanupExpiredHotVideos(ctx context.Context, cutoffMs int64, keepTopN int) error {
	// 1. 批量取出过期成员
	expiredPairs, err := r.rdb.ZrangebyscoreWithScoresAndLimitCtx(
		ctx, hotVideosActivityKey, math.MinInt64, cutoffMs, 0, math.MaxInt32)
	if err != nil {
		return err
	}

	if len(expiredPairs) > 0 {
		members := make([]string, 0, len(expiredPairs))
		for _, p := range expiredPairs {
			members = append(members, p.Key)
		}

		if err := r.rdb.Pipelined(func(pipe redis.Pipeliner) error {
			pipe.ZRem(ctx, hotVideosKey, members)
			pipe.ZRem(ctx, hotVideosActivityKey, members)
			return nil
		}); err != nil {
			return err
		}
	}

	// 2. 控制规模：只保留热度最高的 keepTopN 个（s09）。
	// rank 按 score 升序，0 是热度最低的。修复前删的是 rank keepTopN 到末尾，也就是热度**最高**的那些，
	// 留下了最冷的 keepTopN 个；活跃时间那个 ZSet 又按活跃时间单独裁剪，两边留下的成员对不上。
	// 现在先找出热度最低的那批，再从两个 ZSet 里一起删。
	if keepTopN > 0 {
		coldest, err := r.rdb.ZrangeCtx(ctx, hotVideosKey, 0, int64(-keepTopN-1))
		if err != nil {
			return err
		}
		if len(coldest) > 0 {
			if err := r.rdb.Pipelined(func(pipe redis.Pipeliner) error {
				pipe.ZRem(ctx, hotVideosKey, coldest)
				pipe.ZRem(ctx, hotVideosActivityKey, coldest)
				return nil
			}); err != nil {
				return err
			}
		}
	}

	return nil
}

// SetHotScores 覆盖已在热门榜里的视频的热度分（ZADD XX：不存在的不新增），不动活跃时间（s09）。
// 定时重算用：热度会随时间衰减，但只有发生互动时才会重算，没人互动的视频会一直停在当时的分数上。
func (r *FeedRepo) SetHotScores(ctx context.Context, scores map[int64]int64) error {
	if len(scores) == 0 {
		return nil
	}
	return r.rdb.Pipelined(func(pipe redis.Pipeliner) error {
		for id, score := range scores {
			pipe.ZAddXX(ctx, hotVideosKey, redis.Z{Score: float64(score), Member: strconv.FormatInt(id, 10)})
		}
		return nil
	})
}

// GetHotVideosByCursor 从 hot:videos 取 (热度分, video_id) 严格小于游标的索引，按热度倒序。
// cursorVideoID 为 0 表示第一页（热度分本身可能是 0，不能用它判断）。
//
// 修复前把上下界传反了：go-zero 的参数是 (min, max)，原来传的是 (cursorScore-1, -inf)，
// 相当于 ZREVRANGEBYSCORE key -inf cursorScore-1，max < min，永远返回空，热门榜一直在走 MySQL 兜底（s08）。
func (r *FeedRepo) GetHotVideosByCursor(ctx context.Context, cursorScore, cursorVideoID int64, limit int) ([]types.FeedIndex, error) {
	if cursorVideoID == 0 {
		cursorScore = 0
	}
	return r.pageBefore(ctx, hotVideosKey, cursorScore, cursorVideoID, limit)
}

func (r *FeedRepo) pairsToIndexes(pairs []redis.Pair) []types.FeedIndex {
	indexes := make([]types.FeedIndex, 0, len(pairs))
	for _, p := range pairs {
		id, err := strconv.ParseInt(p.Key, 10, 64)
		if err != nil {
			continue
		}
		indexes = append(indexes, types.FeedIndex{VideoID: id, Score: int64(p.Score)})
	}
	return indexes
}
