package cache

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/zeromicro/go-zero/core/stores/redis"
)

// fakeSource 扮演 MySQL：Redis 里的数据丢了以后从这里重建。
type fakeSource struct {
	likers map[int64][]int64 // video_id → user_ids
	liked  map[int64][]int64 // user_id → video_ids，新的在前
	calls  int64
	delay  time.Duration // 模拟 MySQL 查询耗时
}

func (f *fakeSource) GetLikeUserIDsByVideoID(_ context.Context, videoID int64) ([]int64, error) {
	atomic.AddInt64(&f.calls, 1)
	time.Sleep(f.delay)
	return f.likers[videoID], nil
}
func (f *fakeSource) GetFavoriteUserIDsByVideoID(context.Context, int64) ([]int64, error) {
	return nil, nil
}
func (f *fakeSource) GetRecentLikedVideoIDs(_ context.Context, userID int64, _ int) ([]int64, error) {
	return f.liked[userID], nil
}
func (f *fakeSource) GetRecentFavoritedVideoIDs(context.Context, int64, int) ([]int64, error) {
	return nil, nil
}

func newCache(t *testing.T, src Source) (*LikeCountCache, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.MustNewRedis(redis.RedisConf{Host: mr.Addr(), Type: redis.NodeType})
	return NewLikeCountCache(rdb, src), mr
}

// 用户的点赞列表里存的必须是 video_id：存成 user_id 的话，“我的点赞”永远只有自己一个成员，
// 网关拿它当 video_id 去查，结果是空列表。
func TestLikeListStoresVideoIDs(t *testing.T) {
	c, mr := newCache(t, &fakeSource{})
	ctx := context.Background()
	for _, vid := range []int64{100, 200, 300} {
		if ok, err := c.LikeVideo(ctx, 7, vid); err != nil || !ok {
			t.Fatalf("like video %d: ok=%v err=%v", vid, ok, err)
		}
	}
	members, _ := mr.ZMembers("user:like:videos:7")
	for _, m := range members {
		if m == "7" {
			t.Fatalf("liked-videos list contains the user's own id: %v", members)
		}
	}
	ids, total, err := c.GetLikedVideoIDs(ctx, 7, 1, 10)
	if err != nil {
		t.Fatal(err)
	}
	if total != 3 || !reflect.DeepEqual(ids, []int64{300, 200, 100}) {
		t.Fatalf("liked videos = %v (total %d), want [300 200 100] (3)", ids, total)
	}
}

// 关系集合不在 Redis 里（过期、被淘汰、Redis 重启）时，先从 MySQL 重建，再处理这次点赞。
// 直接在空集合上 SADD 的话，集合里只剩这一个人，syncer 随后会把 MySQL 里其他人的点赞删掉。
func TestLikeRebuildsMissingUsersFromSource(t *testing.T) {
	src := &fakeSource{likers: map[int64][]int64{5: {10, 11, 12}}}
	c, mr := newCache(t, src)
	ctx := context.Background()

	if ok, err := c.LikeVideo(ctx, 13, 5); err != nil || !ok {
		t.Fatalf("like: ok=%v err=%v", ok, err)
	}
	members, _ := mr.SMembers("video:like:users:5")
	if len(members) != 4 {
		t.Fatalf("users of video 5 = %v, want the 3 from MySQL plus 13", members)
	}
	if ok, _ := c.LikeVideo(ctx, 10, 5); ok {
		t.Fatal("user 10 already liked video 5 in MySQL; liking again must be a no-op")
	}
	if liked, _ := c.IsLiked(ctx, 11, 5); !liked {
		t.Fatal("IsLiked(11, 5) = false after rebuild")
	}
	if src.calls != 1 {
		t.Fatalf("rebuilt %d times, want once", src.calls)
	}
}

// 重建时要叠加还没落库的变更：MySQL 里 11 还在，但 Redis 里已经记了一条“11 取消”。
func TestRebuildAppliesPendingOps(t *testing.T) {
	src := &fakeSource{likers: map[int64][]int64{5: {10, 11}}}
	c, mr := newCache(t, src)
	ctx := context.Background()
	mr.HSet("video:like:ops:5", "11", "0")

	if liked, err := c.IsLiked(ctx, 11, 5); err != nil || liked {
		t.Fatalf("IsLiked(11, 5) = %v, %v; want false because of the pending cancel", liked, err)
	}
	if liked, _ := c.IsLiked(ctx, 10, 5); !liked {
		t.Fatal("IsLiked(10, 5) = false, want true")
	}
}

func TestPendingOpsLifecycle(t *testing.T) {
	c, mr := newCache(t, &fakeSource{})
	ctx := context.Background()

	_, _ = c.LikeVideo(ctx, 1, 9)
	_, _ = c.LikeVideo(ctx, 2, 9)
	_, _ = c.CancelLikeVideo(ctx, 2, 9) // 最后一次操作为准
	_, _ = c.LikeVideo(ctx, 3, 9)

	dirty, _ := c.PeekDirtyVideos(ctx, Like, 10)
	if !reflect.DeepEqual(dirty, []int64{9}) {
		t.Fatalf("dirty = %v, want [9]", dirty)
	}

	adds, removes, err := c.TakePendingOps(ctx, Like, 9)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(sorted(adds)) != "[1 3]" || fmt.Sprint(removes) != "[2]" {
		t.Fatalf("adds=%v removes=%v, want [1 3] and [2]", adds, removes)
	}

	// 落库还没完成时又来了一个点赞：它进新的 ops，不影响正在处理的 inflight
	_, _ = c.LikeVideo(ctx, 4, 9)
	again, _, _ := c.TakePendingOps(ctx, Like, 9)
	if fmt.Sprint(sorted(again)) != "[1 3]" {
		t.Fatalf("second take before FinishSync = %v, want the same inflight batch [1 3]", again)
	}

	if err := c.FinishSync(ctx, Like, 9, 3); err != nil {
		t.Fatal(err)
	}
	if mr.Exists("video:like:ops:inflight:9") {
		t.Fatal("inflight not removed after FinishSync")
	}
	if ok, _ := mr.SIsMember("video:like:dirty", "9"); !ok {
		t.Fatal("video 9 has a newer pending op (user 4) and must stay dirty")
	}
	next, _, _ := c.TakePendingOps(ctx, Like, 9)
	if fmt.Sprint(next) != "[4]" {
		t.Fatalf("next batch = %v, want [4]", next)
	}
	_ = c.FinishSync(ctx, Like, 9, 4)
	if ok, _ := mr.SIsMember("video:like:dirty", "9"); ok {
		t.Fatal("video 9 still dirty after everything was flushed")
	}
	if v := mr.HGet("video:like:count", "9"); v != "4" {
		t.Fatalf("count cache = %q, want 4", v)
	}
}

func sorted(xs []int64) []int64 {
	out := append([]int64(nil), xs...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

// 一个热门视频的点赞集合刚过期，100 个请求同时问“我点没点赞”：
// 同一时刻只能有一次重建（一次 MySQL 全量查询），其余的等它完成。
func TestConcurrentRebuildHitsMySQLOnce(t *testing.T) {
	likers := make([]int64, 5000)
	for i := range likers {
		likers[i] = int64(i + 1)
	}
	src := &fakeSource{likers: map[int64][]int64{100: likers}, delay: 30 * time.Millisecond}
	c, _ := newCache(t, src)
	ctx := context.Background()

	var wg sync.WaitGroup
	var wrong int32
	for u := int64(1); u <= 100; u++ {
		wg.Add(1)
		go func(u int64) {
			defer wg.Done()
			ok, err := c.IsLiked(ctx, u, 100)
			if err != nil || !ok {
				atomic.AddInt32(&wrong, 1)
			}
		}(u)
	}
	wg.Wait()
	if wrong != 0 {
		t.Fatalf("%d callers got a wrong answer", wrong)
	}
	if n := atomic.LoadInt64(&src.calls); n != 1 {
		t.Fatalf("MySQL was queried %d times for one cold key", n)
	}
}

// 第一个触发重建的请求被客户端取消了，等在后面的请求不能跟着失败。
func TestRebuildSurvivesFirstCallerCancel(t *testing.T) {
	src := &fakeSource{likers: map[int64][]int64{100: {7}}, delay: 30 * time.Millisecond}
	c, _ := newCache(t, src)
	first, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := c.IsLiked(first, 7, 100); done <- err }()
	time.Sleep(5 * time.Millisecond)
	cancel()
	ok, err := c.IsLiked(context.Background(), 7, 100)
	if err != nil || !ok {
		t.Fatalf("second caller: ok=%v err=%v", ok, err)
	}
	<-done
}

// 批量查询和逐个查询结果一致，包括集合不在 Redis 里、需要重建的视频。
func TestIsMembersMatchesIsMember(t *testing.T) {
	src := &fakeSource{likers: map[int64][]int64{300: {7, 8}}}
	c, _ := newCache(t, src)
	ctx := context.Background()
	for _, vid := range []int64{100, 200} {
		if _, err := c.LikeVideo(ctx, 7, vid); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.LikeVideo(ctx, 9, 200); err != nil { // 200 的集合存在，但不含用户 8
		t.Fatal(err)
	}
	// 100、200 点过；300 的集合不在 Redis（要从“MySQL”重建，里面有 7）；400 谁都没点过
	got, err := c.AreLiked(ctx, 7, []int64{100, 200, 300, 400})
	if err != nil {
		t.Fatal(err)
	}
	want := map[int64]bool{100: true, 200: true, 300: true, 400: false}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("AreLiked = %v, want %v", got, want)
	}
	for vid, w := range want {
		if one, _ := c.IsLiked(ctx, 7, vid); one != w {
			t.Fatalf("IsLiked(%d) = %v, AreLiked said %v", vid, one, w)
		}
	}
	if got, _ := c.AreLiked(ctx, 8, []int64{200}); got[200] {
		t.Fatal("user 8 never liked video 200")
	}
}

// 回源写计数和 syncer 写计数会撞：回源先读到 MySQL 的旧值，syncer 落库后把新值写进缓存，
// 回源这时候再写，旧值就把新值盖掉了，而且视频已经不脏，要等下一次有人点赞才会被纠正。
func TestFillCountsDoesNotOverwriteSyncedValue(t *testing.T) {
	c, _ := newCache(t, &fakeSource{})
	ctx := context.Background()

	staleFromMySQL := map[int64]int64{9: 3}
	if err := c.FinishSync(ctx, Like, 9, 5); err != nil {
		t.Fatal(err)
	}
	if err := c.SetLikeCounts(ctx, staleFromMySQL); err != nil {
		t.Fatal(err)
	}
	counts, missing, err := c.GetLikeCounts(ctx, []int64{9})
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) != 0 || counts[9] != 5 {
		t.Fatalf("count = %v (missing %v), want 5 from the syncer", counts, missing)
	}

	if err := c.SetLikeCounts(ctx, map[int64]int64{10: 2}); err != nil {
		t.Fatal(err)
	}
	counts, _, _ = c.GetLikeCounts(ctx, []int64{10})
	if counts[10] != 2 {
		t.Fatalf("count of an uncached video = %d, want 2", counts[10])
	}
}
