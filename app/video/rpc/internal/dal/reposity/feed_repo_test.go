package reposity

import (
	"context"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/zeromicro/go-zero/core/stores/redis"

	"go_zero-tiktok/pkg/contract"
)

func newFeedRepo(t *testing.T) (*FeedRepo, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	return NewFeedRepo(redis.MustNewRedis(redis.RedisConf{Host: mr.Addr(), Type: redis.NodeType})), mr
}

// sampleVideos 25 个视频：有几组在同一毫秒发布，ID 位数也不一样（9、10、11 位），
// 用来检查同分精断和“字典序 ≠ 数值序”。
func sampleVideos(base time.Time) []types.FeedIndex {
	var xs []types.FeedIndex
	ids := []int64{
		7, 8, 9, 10, 11, 99, 100, 101, 102, 998, 999, 1000, 1001,
		12345, 23456, 34567, 45678, 56789, 67890, 78901, 89012, 90123, 100000, 100001, 100002,
	}
	for i, id := range ids {
		// 每 3 个视频共用一个发布时间
		at := base.Add(time.Duration(i/3) * time.Millisecond)
		xs = append(xs, types.FeedIndex{VideoID: id, Score: at.UnixMilli()})
	}
	return xs
}

// wantOrder 期望的完整顺序：(score, video_id) 倒序
func wantOrder(xs []types.FeedIndex) []types.FeedIndex {
	out := append([]types.FeedIndex(nil), xs...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].VideoID > out[j].VideoID
	})
	return out
}

// pageAll 用游标一页一页翻到底，收集所有结果
func pageAll(t *testing.T, fetch func(beforeMs, beforeID int64) []types.FeedIndex) []types.FeedIndex {
	t.Helper()
	var got []types.FeedIndex
	var beforeMs, beforeID int64
	for i := 0; i < 100; i++ {
		page := fetch(beforeMs, beforeID)
		if len(page) == 0 {
			return got
		}
		got = append(got, page...)
		last := page[len(page)-1]
		beforeMs, beforeID = last.Score, last.VideoID
	}
	t.Fatal("paging never ended: the cursor does not move forward")
	return nil
}

// 游标翻页要取比游标更旧的视频，一页页翻到底，不重复。
func TestInboxPagingReturnsEveryVideoOnceInOrder(t *testing.T) {
	repo, _ := newFeedRepo(t)
	ctx := context.Background()
	videos := sampleVideos(time.UnixMilli(1796700000000))
	for _, v := range videos {
		if err := repo.FanoutInbox(ctx, v.VideoID, []int64{42}, time.UnixMilli(v.Score)); err != nil {
			t.Fatal(err)
		}
	}

	for _, size := range []int{1, 2, 4, 7, 30} {
		got := pageAll(t, func(ms, id int64) []types.FeedIndex {
			page, err := repo.GetUserInbox(ctx, 42, ms, id, size)
			if err != nil {
				t.Fatal(err)
			}
			if len(page) > size {
				t.Fatalf("page size %d returned %d items", size, len(page))
			}
			return page
		})
		if want := wantOrder(videos); !reflect.DeepEqual(got, want) {
			t.Fatalf("page size %d:\n got %v\nwant %v", size, got, want)
		}
	}
}

func TestGlobalPoolPaging(t *testing.T) {
	repo, _ := newFeedRepo(t)
	ctx := context.Background()
	videos := sampleVideos(time.Now().Add(-time.Hour))
	for _, v := range videos {
		if err := repo.AddToGlobalPool(ctx, v.VideoID, time.UnixMilli(v.Score)); err != nil {
			t.Fatal(err)
		}
	}
	got := pageAll(t, func(ms, id int64) []types.FeedIndex {
		page, err := repo.GetGlobalPool(ctx, ms, id, 4)
		if err != nil {
			t.Fatal(err)
		}
		return page
	})
	if want := wantOrder(videos); !reflect.DeepEqual(got, want) {
		t.Fatalf("\n got %v\nwant %v", got, want)
	}
}

// 热门榜的 Redis 查询要能翻页（注意 ZREVRANGEBYSCORE 的上下界）。热度分也有同分的情况。
func TestHotVideosFirstPageAndTies(t *testing.T) {
	repo, _ := newFeedRepo(t)
	ctx := context.Background()
	scores := map[int64]int64{1: 5000, 2: 3000, 3: 3000, 4: 3000, 5: 1000, 6: 0, 7: 0}
	var all []types.FeedIndex
	for id, s := range scores {
		if err := repo.RefreshHotScore(ctx, id, s, time.Now()); err != nil {
			t.Fatal(err)
		}
		all = append(all, types.FeedIndex{VideoID: id, Score: s})
	}

	first, err := repo.GetHotVideosByCursor(ctx, 0, 0, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 3 || first[0].VideoID != 1 {
		t.Fatalf("first page = %v, want the 3 hottest starting with video 1", first)
	}

	got := pageAll(t, func(score, id int64) []types.FeedIndex {
		page, err := repo.GetHotVideosByCursor(ctx, score, id, 2)
		if err != nil {
			t.Fatal(err)
		}
		return page
	})
	if want := wantOrder(all); !reflect.DeepEqual(got, want) {
		t.Fatalf("\n got %v\nwant %v", got, want)
	}
}

func TestInboxKeepsOnlyNewest(t *testing.T) {
	repo, mr := newFeedRepo(t)
	ctx := context.Background()
	base := time.UnixMilli(1796700000000)
	for i := int64(1); i <= inboxCap+20; i++ {
		if err := repo.FanoutInbox(ctx, i, []int64{42}, base.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	members, err := mr.ZMembers(inboxKey(42))
	if err != nil {
		t.Fatal(err)
	}
	if len(members) != inboxCap {
		t.Fatalf("inbox has %d entries, want %d", len(members), inboxCap)
	}
	// ZMembers 按 score 升序：剩下的应该是 21..520，最旧的 20 个被删了
	if members[0] != "21" || members[len(members)-1] != "520" {
		t.Fatalf("inbox kept %s..%s, want 21..520", members[0], members[len(members)-1])
	}
}

// 关注时回填、取关时清理
func TestInboxBackfillAndRemove(t *testing.T) {
	repo, _ := newFeedRepo(t)
	ctx := context.Background()
	base := time.UnixMilli(1796700000000).UnixMilli()

	// 已经关注的人发过的视频
	if err := repo.FanoutInbox(ctx, 1, []int64{42}, time.UnixMilli(base+1)); err != nil {
		t.Fatal(err)
	}
	// 新关注了作者 B，回填他的 3 个旧视频
	backfill := []types.FeedIndex{{VideoID: 10, Score: base - 3}, {VideoID: 11, Score: base - 2}, {VideoID: 12, Score: base + 2}}
	if err := repo.AddToInbox(ctx, 42, backfill); err != nil {
		t.Fatal(err)
	}
	page, err := repo.GetUserInbox(ctx, 42, 0, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if ids := idsOf(page); !reflect.DeepEqual(ids, []int64{12, 1, 11, 10}) {
		t.Fatalf("after backfill = %v, want [12 1 11 10]", ids)
	}

	// 取关 B：删掉他的视频（包括一个根本不在收件箱里的）
	if err := repo.RemoveFromInbox(ctx, 42, []int64{10, 11, 12, 13}); err != nil {
		t.Fatal(err)
	}
	page, err = repo.GetUserInbox(ctx, 42, 0, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if ids := idsOf(page); !reflect.DeepEqual(ids, []int64{1}) {
		t.Fatalf("after unfollow = %v, want [1]", ids)
	}
}

func idsOf(xs []types.FeedIndex) []int64 {
	out := make([]int64, 0, len(xs))
	for _, x := range xs {
		out = append(out, x.VideoID)
	}
	return out
}

// 裁剪要删热度最低的（rank 按分数升序），留下热度最高的 keepTopN 个。
func TestCleanupKeepsTheHottest(t *testing.T) {
	repo, mr := newFeedRepo(t)
	ctx := context.Background()
	now := time.Now()
	for id := int64(1); id <= 10; id++ {
		if err := repo.RefreshHotScore(ctx, id, id*100, now); err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.CleanupExpiredHotVideos(ctx, now.Add(-time.Hour).UnixMilli(), 3); err != nil {
		t.Fatal(err)
	}
	hot, _ := mr.ZMembers(hotVideosKey)
	active, _ := mr.ZMembers(hotVideosActivityKey)
	if len(hot) != 3 || hot[0] != "8" || hot[2] != "10" {
		t.Fatalf("hot:videos kept %v, want [8 9 10]", hot)
	}
	if len(active) != 3 {
		t.Fatalf("activity set kept %v, want the same 3 videos", active)
	}
	for _, m := range active {
		if m != "8" && m != "9" && m != "10" {
			t.Fatalf("activity set kept %v, out of sync with hot:videos", active)
		}
	}
}

// SetHotScores 只更新已在榜上的，不把已经清理掉的视频加回来。
func TestSetHotScoresOnlyUpdatesMembers(t *testing.T) {
	repo, mr := newFeedRepo(t)
	ctx := context.Background()
	if err := repo.RefreshHotScore(ctx, 1, 5000, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetHotScores(ctx, map[int64]int64{1: 1200, 2: 9999}); err != nil {
		t.Fatal(err)
	}
	if s, _ := mr.ZScore(hotVideosKey, "1"); s != 1200 {
		t.Fatalf("video 1 score = %v, want 1200", s)
	}
	if members, _ := mr.ZMembers(hotVideosKey); len(members) != 1 {
		t.Fatalf("hot:videos = %v, video 2 must not be added", members)
	}
}

// 推荐打分要的热度分从热门榜批量读：不在榜上的视频不出现在结果里，也不算错误。
func TestGetHotScores(t *testing.T) {
	repo, _ := newFeedRepo(t)
	ctx := context.Background()
	if err := repo.RefreshHotScore(ctx, 1, 35000, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := repo.RefreshHotScore(ctx, 2, 500000, time.Now()); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetHotScores(ctx, []int64{1, 2, 3})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[int64]int64{1: 35000, 2: 500000}; !reflect.DeepEqual(got, want) {
		t.Fatalf("GetHotScores = %v, want %v (video 3 is not on the list)", got, want)
	}
	if empty, err := repo.GetHotScores(ctx, nil); err != nil || len(empty) != 0 {
		t.Fatalf("GetHotScores(nil) = %v, %v", empty, err)
	}
}
