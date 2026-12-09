package worker

import (
	"context"
	"errors"
	"reflect"
	"sort"
	"testing"

	"go_zero-tiktok/app/interaction/rpc/internal/dal/reposity"
	"go_zero-tiktok/app/interaction/rpc/internal/dal/tables/video_stat"
	"go_zero-tiktok/app/interaction/rpc/internal/domain/cache"
	"go_zero-tiktok/pkg/testutil"

	"github.com/alicebob/miniredis/v2"
	"github.com/zeromicro/go-zero/core/stores/redis"
	"gorm.io/gorm"
)

type env struct {
	db     *gorm.DB
	mr     *miniredis.Miniredis
	cache  *cache.LikeCountCache
	repo   *reposity.VideoInteractionRepo
	stat   *reposity.VideoStatRepo
	syncer *LikeCountSyncer
}

func newEnv(t *testing.T) *env {
	t.Helper()
	db := testutil.NewTestDB(t)
	mr := miniredis.RunT(t)
	rdb := redis.MustNewRedis(redis.RedisConf{Host: mr.Addr(), Type: redis.NodeType})
	repo := reposity.NewVideoInteractionRepo(db)
	stat := reposity.NewVideoStatRepo(db)
	c := cache.NewLikeCountCache(rdb, repo)
	return &env{db: db, mr: mr, cache: c, repo: repo, stat: stat, syncer: NewLikeCountSyncer(c, repo, stat)}
}

func (e *env) likers(t *testing.T, videoID int64) []int64 {
	t.Helper()
	ids, err := e.repo.GetLikeUserIDsByVideoID(context.Background(), videoID)
	testutil.AssertNoErr(t, err)
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func (e *env) likeCount(t *testing.T, videoID int64) int64 {
	t.Helper()
	counts, err := e.stat.GetLikeCounts(context.Background(), []int64{videoID})
	testutil.AssertNoErr(t, err)
	return counts[videoID]
}

func (e *env) seedLikes(t *testing.T, videoID int64, users ...int64) {
	t.Helper()
	ctx := context.Background()
	testutil.AssertNoErr(t, video_stat.CreatePopularVideo(ctx, e.db, videoID))
	testutil.AssertNoErr(t, e.repo.BatchAddLikeInteractions(ctx, videoID, users))
	testutil.AssertNoErr(t, e.stat.SetLikeCount(ctx, videoID, int64(len(users))))
}

// L-s06-ttl-wipe：MySQL 里有 3 个历史点赞，Redis 里这个视频的集合已经没了（30 天 TTL 到期、被淘汰、Redis 重启）。
// 第 4 个人点赞、syncer 跑一轮之后，MySQL 应该是 4 个人。修复前 syncer 以 Redis 为准，结果只剩 1 个人。
func TestSyncKeepsHistoryWhenRedisLostTheSet(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.seedLikes(t, 9, 1, 2, 3)

	ok, err := e.cache.LikeVideo(ctx, 4, 9)
	testutil.AssertNoErr(t, err)
	if !ok {
		t.Fatal("like by user 4 was treated as a duplicate")
	}
	testutil.AssertNoErr(t, e.syncer.syncOnce(ctx))

	if got := e.likers(t, 9); !reflect.DeepEqual(got, []int64{1, 2, 3, 4}) {
		t.Fatalf("likers in MySQL = %v, want [1 2 3 4]", got)
	}
	if n := e.likeCount(t, 9); n != 4 {
		t.Fatalf("like_count = %d, want 4", n)
	}
}

// 集合在点赞之后、落库之前丢了：syncer 只回放记录下来的变更，不会因为 Redis 里看不到就删人。
func TestSyncKeepsHistoryWhenSetEvictedBeforeFlush(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.seedLikes(t, 9, 1, 2, 3)

	_, err := e.cache.LikeVideo(ctx, 5, 9)
	testutil.AssertNoErr(t, err)
	e.mr.Del("video:like:users:9")
	testutil.AssertNoErr(t, e.syncer.syncOnce(ctx))

	if got := e.likers(t, 9); !reflect.DeepEqual(got, []int64{1, 2, 3, 5}) {
		t.Fatalf("likers in MySQL = %v, want [1 2 3 5]", got)
	}
}

func TestSyncAppliesCancel(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.seedLikes(t, 9, 1, 2)

	ok, err := e.cache.CancelLikeVideo(ctx, 2, 9)
	testutil.AssertNoErr(t, err)
	if !ok {
		t.Fatal("cancel by user 2 failed: the set should have been rebuilt from MySQL first")
	}
	testutil.AssertNoErr(t, e.syncer.syncOnce(ctx))

	if got := e.likers(t, 9); !reflect.DeepEqual(got, []int64{1}) {
		t.Fatalf("likers in MySQL = %v, want [1]", got)
	}
	if n := e.likeCount(t, 9); n != 1 {
		t.Fatalf("like_count = %d, want 1", n)
	}
}

// 落库失败（MySQL 抖了一下）时，变更和脏标记都要留着，下一轮重试。
type flakyRepo struct {
	*reposity.VideoInteractionRepo
	failures int
}

func (f *flakyRepo) BatchAddLikeInteractions(ctx context.Context, videoID int64, userIDs []int64) error {
	if f.failures > 0 {
		f.failures--
		return errors.New("mysql: connection reset by peer")
	}
	return f.VideoInteractionRepo.BatchAddLikeInteractions(ctx, videoID, userIDs)
}

func TestSyncRetriesAfterMySQLFailure(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.seedLikes(t, 9)
	flaky := &flakyRepo{VideoInteractionRepo: e.repo, failures: 1}
	s := NewLikeCountSyncer(e.cache, flaky, e.stat)

	_, err := e.cache.LikeVideo(ctx, 7, 9)
	testutil.AssertNoErr(t, err)

	testutil.AssertNoErr(t, s.syncOnce(ctx))
	if got := e.likers(t, 9); len(got) != 0 {
		t.Fatalf("likers after the failed round = %v, want none", got)
	}
	if ok, _ := e.mr.SIsMember("video:like:dirty", "9"); !ok {
		t.Fatal("dirty mark was dropped after a failed flush")
	}

	testutil.AssertNoErr(t, s.syncOnce(ctx))
	if got := e.likers(t, 9); !reflect.DeepEqual(got, []int64{7}) {
		t.Fatalf("likers after retry = %v, want [7]", got)
	}
	if ok, _ := e.mr.SIsMember("video:like:dirty", "9"); ok {
		t.Fatal("video still dirty after a successful flush")
	}
}
