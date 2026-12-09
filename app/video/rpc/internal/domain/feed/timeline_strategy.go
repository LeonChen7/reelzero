package feed

import (
	"context"

	"go_zero-tiktok/pkg/contract"
	"go_zero-tiktok/pkg/xerr"

	"github.com/zeromicro/go-zero/core/logx"
)

// TimelineStrategy 时间线策略：按发布时间倒序返回全站视频。
// 先读 Redis 的 feed:global 候选池（最近 7 天），翻到池子底部后用同一个游标接着查 MySQL。
type TimelineStrategy struct {
	videoRepo   domainVideoRepo
	popularRepo domainPopularRepo
	feedRepo    domainFeedRepo
}

// NewTimelineStrategy 创建时间线策略。
func NewTimelineStrategy(videoRepo domainVideoRepo, popularRepo domainPopularRepo, feedRepo domainFeedRepo) *TimelineStrategy {
	return &TimelineStrategy{
		videoRepo:   videoRepo,
		popularRepo: popularRepo,
		feedRepo:    feedRepo,
	}
}

// Name 返回策略名。
func (s *TimelineStrategy) Name() string {
	return "timeline"
}

// GetFeed 读取时间线 Feed 一页。
//
// 游标是 (发布时间毫秒, video_id)，Redis 和 MySQL 用同一个比较 (score, id) < (cursor)，
// 所以从候选池翻到 MySQL 时首尾相接，不重复也不遗漏（s08）。
//
// 修复前登录用户还会合并自己的收件箱。收件箱里的视频在 7 天内都已经在候选池里，合并不增加任何内容；
// 超过 7 天后候选池翻完了、收件箱还有，这几页就只剩关注的人的旧视频，接着 MySQL 又从收件箱的末尾开始，
// 中间别人发的视频被整段跳过。时间线本来就是全站的，不需要收件箱。
func (s *TimelineStrategy) GetFeed(ctx context.Context, viewerID int64, cursor string, limit int32) (*Result, error) {
	parsedCursor, err := DecodeTimelineCursor(cursor)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		return nil, xerr.NewInvalidParam("每页数量必须在1-100之间")
	}

	var beforeMs, beforeID int64
	if parsedCursor != nil {
		beforeMs, beforeID = parsedCursor.PublishedAt, parsedCursor.VideoID
	}

	videos, hasMore, next, err := s.page(ctx, beforeMs, beforeID, limit)
	if err != nil {
		return nil, err
	}

	total := int64(len(videos))
	if hasMore {
		total = int64(len(videos)) + 1 // 兼容旧 total 语义：还有下一页时多 1
	}

	return &Result{
		Videos:     videos,
		Populars:   batchGetPopulars(ctx, videos, s.popularRepo),
		NextCursor: next,
		HasMore:    hasMore,
		Total:      total,
	}, nil
}

// page 先查候选池，候选池在这个游标之后没有数据（或 Redis 出错）时查 MySQL。都多取一条来判断还有没有下一页。
func (s *TimelineStrategy) page(ctx context.Context, beforeMs, beforeID int64, limit int32) ([]types.VideoBaseinfo, bool, string, error) {
	if s.feedRepo != nil {
		indexes, err := s.feedRepo.GetGlobalPool(ctx, beforeMs, beforeID, int(limit)+1)
		if err != nil {
			logx.Errorf("get feed from redis failed, fallback to db: %v", err)
		} else if len(indexes) > 0 {
			hasMore := len(indexes) > int(limit)
			if hasMore {
				indexes = indexes[:limit]
			}
			ids := make([]int64, 0, len(indexes))
			for _, idx := range indexes {
				ids = append(ids, idx.VideoID)
			}
			videos, err := s.videoRepo.GetVideosByIDs(ctx, ids)
			if err != nil {
				return nil, false, "", err
			}
			// 候选池只有最近 7 天。这一页取完、池子里没有更多了，但 MySQL 里还有更早的视频，
			// 所以 hasMore 恒为 true：下一页会用同一个游标落到 MySQL，真的没有了再返回 false。
			return videos, true, cursorAfter(indexes), nil
		}
	}

	videos, err := s.videoRepo.GetVideosByCursor(ctx, beforeMs, beforeID, limit+1)
	if err != nil {
		return nil, false, "", err
	}
	hasMore := len(videos) > int(limit)
	if hasMore {
		videos = videos[:limit]
	}
	next := ""
	if len(videos) > 0 {
		last := videos[len(videos)-1]
		next = EncodeTimelineCursor(&TimelineCursor{PublishedAt: last.PublishedAtMs, VideoID: last.VideoID})
	}
	return videos, hasMore, next, nil
}
