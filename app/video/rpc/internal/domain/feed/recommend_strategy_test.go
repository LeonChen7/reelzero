package feed

import (
	"context"
	"fmt"
	"sort"
	"testing"

	"go_zero-tiktok/pkg/contract"
)

// mockRecommendVideoRepo 视频仓库 mock。
type mockRecommendVideoRepo struct {
	videos map[int64]types.VideoBaseinfo
}

func (m *mockRecommendVideoRepo) GetVideosByIDs(ctx context.Context, videoIDs []int64) ([]types.VideoBaseinfo, error) {
	result := make([]types.VideoBaseinfo, 0, len(videoIDs))
	for _, id := range videoIDs {
		if v, ok := m.videos[id]; ok {
			result = append(result, v)
		}
	}
	return result, nil
}

func (m *mockRecommendVideoRepo) GetVideosByCursor(ctx context.Context, publishedAt, videoID int64, limit int32) ([]types.VideoBaseinfo, error) {
	var all []types.FeedIndex
	for id, v := range m.videos {
		all = append(all, types.FeedIndex{VideoID: id, Score: v.PublishedAtMs})
	}
	var out []types.VideoBaseinfo
	for _, x := range before(sortIndexes(all), publishedAt, videoID, int(limit)) {
		out = append(out, m.videos[x.VideoID])
	}
	return out, nil
}

// mockRecommendPopularRepo 热度仓库 mock。
type mockRecommendPopularRepo struct {
	populars map[int64]types.VideoPopular
}

func (m *mockRecommendPopularRepo) GetPopularVideosByIDs(ctx context.Context, videoIDs []int64) (map[int64]types.VideoPopular, error) {
	return m.populars, nil
}

func (m *mockRecommendPopularRepo) GetPopularVideosByCursor(ctx context.Context, score, videoID int64, limit int32) ([]types.VideoPopular, error) {
	return nil, nil
}

// mockRecommendFeedRepo Feed 索引仓库 mock。
type mockRecommendFeedRepo struct {
	global []types.FeedIndex
	hot    []types.FeedIndex
	inbox  []types.FeedIndex
	// hotScores 热门榜里的热度分（真实环境只有 Redis 里有）
	hotScores map[int64]int64
}

func (m *mockRecommendFeedRepo) GetHotScores(ctx context.Context, videoIDs []int64) (map[int64]int64, error) {
	out := map[int64]int64{}
	for _, id := range videoIDs {
		if s, ok := m.hotScores[id]; ok {
			out[id] = s
		}
	}
	return out, nil
}

// 三路都按真实 FeedRepo 的语义分页：(score, id) 严格小于游标，游标全 0 是第一页
func (m *mockRecommendFeedRepo) GetGlobalPool(ctx context.Context, beforeMs, beforeID int64, limit int) ([]types.FeedIndex, error) {
	return before(sortIndexes(m.global), beforeMs, beforeID, limit), nil
}

func (m *mockRecommendFeedRepo) GetUserInbox(ctx context.Context, uid, beforeMs, beforeID int64, limit int) ([]types.FeedIndex, error) {
	return before(sortIndexes(m.inbox), beforeMs, beforeID, limit), nil
}

func (m *mockRecommendFeedRepo) GetHotVideosByCursor(ctx context.Context, cursorScore, cursorVideoID int64, limit int) ([]types.FeedIndex, error) {
	return before(sortIndexes(m.hot), cursorScore, cursorVideoID, limit), nil
}

func sortIndexes(xs []types.FeedIndex) []types.FeedIndex {
	out := append([]types.FeedIndex(nil), xs...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].VideoID > out[j].VideoID
	})
	return out
}

// mockRecommendQoSRepo QoS 仓库 mock。
type mockRecommendQoSRepo struct{}

func (m *mockRecommendQoSRepo) GetQoSMetricsByVideoIDs(ctx context.Context, videoIDs []int64) (map[int64]types.VideoQoSMetrics, error) {
	return map[int64]types.VideoQoSMetrics{}, nil
}

// mockRecommendSeenRepo 曝光仓库 mock。calls 记录查了几次（每次就是一次 Redis 往返）。
type mockRecommendSeenRepo struct {
	seen  map[int64]map[int64]bool
	calls int
}

func (m *mockRecommendSeenRepo) SeenAmong(ctx context.Context, userID int64, videoIDs []int64) (map[int64]bool, error) {
	m.calls++
	out := map[int64]bool{}
	for _, id := range videoIDs {
		if m.seen[userID][id] {
			out[id] = true
		}
	}
	return out, nil
}

func (m *mockRecommendSeenRepo) MarkSeen(ctx context.Context, userID int64, videoIDs []int64) error {
	if m.seen[userID] == nil {
		m.seen[userID] = make(map[int64]bool)
	}
	for _, id := range videoIDs {
		m.seen[userID][id] = true
	}
	return nil
}

func TestRecommendStrategy_GetFeed_Empty(t *testing.T) {
	strategy := NewRecommendStrategy(
		&mockRecommendVideoRepo{},
		&mockRecommendPopularRepo{},
		&mockRecommendFeedRepo{},
		&mockRecommendQoSRepo{},
		&mockRecommendSeenRepo{seen: make(map[int64]map[int64]bool)},
		DefaultRecommendConfig(),
	)

	result, err := strategy.GetFeed(context.Background(), 1, "", 10)
	if err != nil {
		t.Fatalf("GetFeed() error = %v", err)
	}
	if len(result.Videos) != 0 {
		t.Errorf("GetFeed() videos = %d, want 0", len(result.Videos))
	}
	if result.HasMore {
		t.Error("GetFeed() HasMore = true, want false")
	}
}

func TestRecommendStrategy_GetFeed_Dedup(t *testing.T) {
	nowStr := "2026-08-23 12:00:00"
	videos := map[int64]types.VideoBaseinfo{
		1: {VideoID: 1, AuthorID: 100, CreatedAt: nowStr},
		2: {VideoID: 2, AuthorID: 101, CreatedAt: nowStr},
		3: {VideoID: 3, AuthorID: 102, CreatedAt: nowStr},
	}
	populars := map[int64]types.VideoPopular{
		1: {VideoID: 1, HotScore: 100},
		2: {VideoID: 2, HotScore: 200},
		3: {VideoID: 3, HotScore: 300},
	}

	seen := &mockRecommendSeenRepo{
		seen: map[int64]map[int64]bool{
			1: {2: true}, // 用户 1 已看过视频 2
		},
	}

	strategy := NewRecommendStrategy(
		&mockRecommendVideoRepo{videos: videos},
		&mockRecommendPopularRepo{populars: populars},
		&mockRecommendFeedRepo{
			global: []types.FeedIndex{{VideoID: 1}, {VideoID: 2}, {VideoID: 3}},
		},
		&mockRecommendQoSRepo{},
		seen,
		DefaultRecommendConfig(),
	)

	result, err := strategy.GetFeed(context.Background(), 1, "", 10)
	if err != nil {
		t.Fatalf("GetFeed() error = %v", err)
	}

	// 视频 2 已被曝光，不应出现在结果中
	for _, v := range result.Videos {
		if v.VideoID == 2 {
			t.Error("GetFeed() returned already seen video 2")
		}
	}

	// 写入曝光后，视频 1 和 3 应被标记
	if !seen.seen[1][1] || !seen.seen[1][3] {
		t.Error("GetFeed() did not mark returned videos as seen")
	}
}

func TestRecommendStrategy_GetFeed_AuthorDiversity(t *testing.T) {
	nowStr := "2026-08-23 12:00:00"
	videos := map[int64]types.VideoBaseinfo{
		1: {VideoID: 1, AuthorID: 100, CreatedAt: nowStr},
		2: {VideoID: 2, AuthorID: 100, CreatedAt: nowStr},
		3: {VideoID: 3, AuthorID: 100, CreatedAt: nowStr},
		4: {VideoID: 4, AuthorID: 101, CreatedAt: nowStr},
	}
	populars := map[int64]types.VideoPopular{
		1: {VideoID: 1, HotScore: 400},
		2: {VideoID: 2, HotScore: 300},
		3: {VideoID: 3, HotScore: 200},
		4: {VideoID: 4, HotScore: 100},
	}

	strategy := NewRecommendStrategy(
		&mockRecommendVideoRepo{videos: videos},
		&mockRecommendPopularRepo{populars: populars},
		&mockRecommendFeedRepo{
			global: []types.FeedIndex{{VideoID: 1}, {VideoID: 2}, {VideoID: 3}, {VideoID: 4}},
		},
		&mockRecommendQoSRepo{},
		&mockRecommendSeenRepo{seen: make(map[int64]map[int64]bool)},
		RecommendConfig{
			FetchFactor:     2,
			MaxAuthorRepeat: 2,
			SeenTTL:         DefaultRecommendConfig().SeenTTL,
			SeenMaxSize:     DefaultRecommendConfig().SeenMaxSize,
			Weights:         DefaultScorerWeights(),
		},
	)

	result, err := strategy.GetFeed(context.Background(), 1, "", 2)
	if err != nil {
		t.Fatalf("GetFeed() error = %v", err)
	}
	if len(result.Videos) != 2 {
		t.Fatalf("GetFeed() videos = %d, want 2", len(result.Videos))
	}

	// 每页最多 2 条同作者，所以前两条应该是视频 1 和 2（同作者 100）
	// 但视频 4（作者 101）应该排在第三位，这里 limit=2，所以结果里最多只有作者 100 的视频
	authorCount := make(map[int64]int)
	for _, v := range result.Videos {
		authorCount[v.AuthorID]++
	}
	for authorID, count := range authorCount {
		if count > 2 {
			t.Errorf("author %d appeared %d times, max 2", authorID, count)
		}
	}
}

// catalog n 个视频，每个作者 2 个，发布时间各不相同；populars 里热度分随机分布。
func catalog(n int) (map[int64]types.VideoBaseinfo, map[int64]types.VideoPopular, []types.FeedIndex) {
	videos := map[int64]types.VideoBaseinfo{}
	populars := map[int64]types.VideoPopular{}
	var idx []types.FeedIndex
	base := int64(1796700000000)
	for i := int64(1); i <= int64(n); i++ {
		ms := base + i*60_000
		videos[i] = types.VideoBaseinfo{VideoID: i, AuthorID: 1000 + i/2, PublishedAtMs: ms}
		populars[i] = types.VideoPopular{VideoID: i, HotScore: (i * 7919) % 1000}
		idx = append(idx, types.FeedIndex{VideoID: i, Score: ms})
	}
	return videos, populars, idx
}

// scroll 像前端一样一页页往下刷，直到 has_more 为 false。
func scroll(t *testing.T, s *RecommendStrategy, viewer int64, limit int32) []int64 {
	t.Helper()
	var got []int64
	cursor := ""
	for page := 0; page < 200; page++ {
		res, err := s.GetFeed(context.Background(), viewer, cursor, limit)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range res.Videos {
			got = append(got, v.VideoID)
		}
		if !res.HasMore {
			return got
		}
		cursor = res.NextCursor
	}
	t.Fatal("never reached the end")
	return nil
}

// 每一路召回要能越过看过的往下找：一直刷，直到把整个库看完，而且一个都不重复。
func TestRecommendKeepsGoingUntilTheCatalogIsExhausted(t *testing.T) {
	videos, populars, idx := catalog(120)
	seen := &mockRecommendSeenRepo{seen: map[int64]map[int64]bool{}}
	s := NewRecommendStrategy(
		&mockRecommendVideoRepo{videos: videos},
		&mockRecommendPopularRepo{populars: populars},
		&mockRecommendFeedRepo{global: idx[60:], hot: idx[100:]}, // 候选池只有较新的 60 个，其余只在 MySQL 里
		&mockRecommendQoSRepo{},
		seen,
		DefaultRecommendConfig(),
	)

	got := scroll(t, s, 1, 6)
	uniq := map[int64]bool{}
	for _, id := range got {
		if uniq[id] {
			t.Fatalf("video %d shown twice", id)
		}
		uniq[id] = true
	}
	if len(uniq) != 120 {
		t.Fatalf("saw %d of 120 videos before the feed ended", len(uniq))
	}
}

// 查曝光记录要批量：每翻一页召回只查一次，不是每个候选查一次。
func TestRecommendChecksSeenOncePerScannedPage(t *testing.T) {
	videos, populars, idx := catalog(40)
	seen := &mockRecommendSeenRepo{seen: map[int64]map[int64]bool{}}
	s := NewRecommendStrategy(
		&mockRecommendVideoRepo{videos: videos},
		&mockRecommendPopularRepo{populars: populars},
		&mockRecommendFeedRepo{global: idx, hot: idx, inbox: idx},
		&mockRecommendQoSRepo{},
		seen,
		DefaultRecommendConfig(),
	)
	if _, err := s.GetFeed(context.Background(), 1, "", 20); err != nil {
		t.Fatal(err)
	}
	// 三路各翻一页（每页 60 > 40，一页就翻完），一共 3 次
	if seen.calls != 3 {
		t.Fatalf("SeenAmong called %d times for one page, want 3 (one per source page)", seen.calls)
	}
}

// 不按推荐分翻页：因为同作者打散被跳过的高分视频，后面的页里要能出现。
func TestRecommendDoesNotLoseVideosSkippedForAuthorDiversity(t *testing.T) {
	videos := map[int64]types.VideoBaseinfo{}
	hot := map[int64]int64{}
	var idx []types.FeedIndex
	for i := int64(1); i <= 6; i++ {
		author := int64(100) // 1、2、3 是同一个作者，分数最高
		if i > 3 {
			author = 100 + i
		}
		videos[i] = types.VideoBaseinfo{VideoID: i, AuthorID: author, PublishedAtMs: 1796700000000}
		hot[i] = 10000 - i*1000
		idx = append(idx, types.FeedIndex{VideoID: i, Score: 1796700000000})
	}
	s := NewRecommendStrategy(
		&mockRecommendVideoRepo{videos: videos},
		&mockRecommendPopularRepo{populars: map[int64]types.VideoPopular{}},
		&mockRecommendFeedRepo{global: idx, hotScores: hot},
		&mockRecommendQoSRepo{},
		&mockRecommendSeenRepo{seen: map[int64]map[int64]bool{}},
		DefaultRecommendConfig(),
	)
	got := scroll(t, s, 1, 3)
	if fmt.Sprint(got[:3]) != "[1 2 4]" {
		t.Fatalf("first page = %v, want [1 2 4] (video 3 skipped: author 100 already twice)", got[:3])
	}
	found := false
	for _, id := range got[3:] {
		if id == 3 {
			found = true
		}
	}
	if !found {
		t.Fatalf("video 3 never came back on later pages: %v", got)
	}
}

// 全都看过了：首页不空，把看过的按推荐分重新放一遍；续页到此为止。
func TestRecommendReplaysSeenVideosOnFirstPageOnly(t *testing.T) {
	videos, populars, idx := catalog(5)
	seen := &mockRecommendSeenRepo{seen: map[int64]map[int64]bool{1: {1: true, 2: true, 3: true, 4: true, 5: true}}}
	s := NewRecommendStrategy(
		&mockRecommendVideoRepo{videos: videos},
		&mockRecommendPopularRepo{populars: populars},
		&mockRecommendFeedRepo{global: idx},
		&mockRecommendQoSRepo{},
		seen,
		DefaultRecommendConfig(),
	)
	first, err := s.GetFeed(context.Background(), 1, "", 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Videos) != 3 || first.HasMore {
		t.Fatalf("first page = %d videos, has_more %v; want 3 replayed videos and has_more false", len(first.Videos), first.HasMore)
	}
	next, err := s.GetFeed(context.Background(), 1, first.NextCursor, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(next.Videos) != 0 {
		t.Fatalf("a continuation page replayed %d seen videos", len(next.Videos))
	}
}

// 没登录就没有曝光记录，没法去重，退回按时间线分页。
func TestRecommendLoggedOutFallsBackToTimeline(t *testing.T) {
	videos, populars, idx := catalog(10)
	s := NewRecommendStrategy(
		&mockRecommendVideoRepo{videos: videos},
		&mockRecommendPopularRepo{populars: populars},
		&mockRecommendFeedRepo{global: idx},
		&mockRecommendQoSRepo{},
		&mockRecommendSeenRepo{seen: map[int64]map[int64]bool{}},
		DefaultRecommendConfig(),
	)
	got := scroll(t, s, 0, 4)
	if fmt.Sprint(got) != "[10 9 8 7 6 5 4 3 2 1]" {
		t.Fatalf("logged-out feed = %v, want newest first", got)
	}
}

// 热度分只在 Redis 的热门榜里；popularRepo（MySQL 的 video_stat）没有这一列，返回的 HotScore 永远是 0。
// 打分必须从热门榜取。之前的测试在 populars 里直接给 HotScore 赋值，真实仓储从来不填，线上热度这一项一直是 0。
func TestRecommendRanksByHotListScore(t *testing.T) {
	videos := map[int64]types.VideoBaseinfo{}
	var idx []types.FeedIndex
	for i := int64(1); i <= 3; i++ {
		videos[i] = types.VideoBaseinfo{VideoID: i, AuthorID: 100 + i, PublishedAtMs: 1796700000000}
		idx = append(idx, types.FeedIndex{VideoID: i, Score: 1796700000000})
	}
	s := NewRecommendStrategy(
		&mockRecommendVideoRepo{videos: videos},
		&mockRecommendPopularRepo{populars: map[int64]types.VideoPopular{}}, // 和 MySQL 一样：没有热度分
		&mockRecommendFeedRepo{global: idx, hotScores: map[int64]int64{1: 35000, 2: 500000}},
		&mockRecommendQoSRepo{},
		&mockRecommendSeenRepo{seen: map[int64]map[int64]bool{}},
		DefaultRecommendConfig(),
	)
	res, err := s.GetFeed(context.Background(), 1, "", 3)
	if err != nil {
		t.Fatal(err)
	}
	var got []int64
	for _, v := range res.Videos {
		got = append(got, v.VideoID)
	}
	if fmt.Sprint(got) != "[2 1 3]" {
		t.Fatalf("order = %v, want [2 1 3] (by hot-list score; video 3 is not on the list)", got)
	}
	// 返回给前端的是原始热度分，不是打分用的换算值
	if res.Populars[0].HotScore != 500000 {
		t.Fatalf("returned hot score = %d, want the raw 500000", res.Populars[0].HotScore)
	}
}

// 热度分换算到 0~10000：mid 处得 5000，单调递增，有上界，不在榜上得 0。
func TestHotTerm(t *testing.T) {
	if got := hotTerm(35000, 35000); got != 5000 {
		t.Fatalf("hotTerm(mid) = %d, want 5000", got)
	}
	if hotTerm(0, 35000) != 0 || hotTerm(-1, 35000) != 0 {
		t.Fatal("a video that is not on the hot list must score 0")
	}
	prev := int64(-1)
	for _, s := range []int64{1, 1000, 35000, 100000, 1000000, 100000000} {
		got := hotTerm(s, 35000)
		if got <= prev || got > 10000 {
			t.Fatalf("hotTerm(%d) = %d: must increase and stay within 10000 (previous %d)", s, got, prev)
		}
		prev = got
	}
}
