package feed

import (
	"context"
	"strings"
	"time"

	"go_zero-tiktok/pkg/contract"
	myutils "go_zero-tiktok/pkg/utils"

	"github.com/zeromicro/go-zero/core/logx"
)

// batchGetPopulars 根据视频列表批量查询 visit_count 等热度统计。
// video 表与 video_stat 表按 video_id 一一对应，缺失统计视为 0。
func batchGetPopulars(ctx context.Context, videos []types.VideoBaseinfo, popularRepo domainPopularRepo) []types.VideoPopular {
	if len(videos) == 0 {
		return nil
	}

	videoIDs := make([]int64, 0, len(videos))
	for _, v := range videos {
		videoIDs = append(videoIDs, v.VideoID)
	}

	populars, err := popularRepo.GetPopularVideosByIDs(ctx, videoIDs)
	if err != nil {
		logx.Errorf("batchGetPopulars failed: %v", err)
		populars = map[int64]types.VideoPopular{}
	}

	result := make([]types.VideoPopular, 0, len(videos))
	for _, v := range videos {
		result = append(result, populars[v.VideoID])
	}
	return result
}

// cursorAfter 用这一页最后一个索引生成下一页的游标（s08）。
//
// 修复前用最后一个视频的 CreatedAt 字符串反解时间：那个字符串只精确到秒，而且是按服务器时区格式化、
// 再按 UTC 解析的，在 UTC-6 的机器上游标会凭空早 6 小时。索引里的 score 就是发布时间的毫秒值，直接用它。
// 也不能用“最后一个视频”：视频被删了、查不到时，它会比索引少，游标就落在了这一页中间。
func cursorAfter(indexes []types.FeedIndex) string {
	if len(indexes) == 0 {
		return ""
	}
	last := indexes[len(indexes)-1]
	return EncodeTimelineCursor(&TimelineCursor{PublishedAt: last.Score, VideoID: last.VideoID})
}

// lastPublishedAtMs 解析视频创建时间为毫秒时间戳，只精确到秒。Feed 游标不再用它，推荐打分的新鲜度还在用（s09）。
//
// 这个字符串是 myutils.TimeToStr 按本机时区格式化的（MySQL DSN 是 loc=Local），所以也要按本机时区解析。
// 修复前用 time.Parse 按 UTC 解析：在 UTC+8 的机器上时间被推到 8 小时以后，在 UTC-6 的机器上提前 6 小时。
// TestScorer_Score 在作者的时区能过，在美国中部时区会失败（s08）。
func lastPublishedAtMs(createdAt string) (int64, error) {
	createdAt = strings.TrimSpace(createdAt)
	if createdAt == "" {
		return 0, nil
	}
	t, err := time.ParseInLocation(myutils.DefaultTimeLayout, createdAt, time.Local)
	if err != nil {
		return 0, err
	}
	return t.UnixMilli(), nil
}
