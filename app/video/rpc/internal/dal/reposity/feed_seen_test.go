package reposity

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/zeromicro/go-zero/core/stores/redis"
)

func newSeenRepo(t *testing.T) (*FeedSeenRepo, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	return NewFeedSeenRepo(redis.MustNewRedis(redis.RedisConf{Host: mr.Addr(), Type: redis.NodeType})), mr
}

// SeenAmong 一次查出一批里看过的；没看过的不在结果里。
func TestSeenAmong(t *testing.T) {
	repo, _ := newSeenRepo(t)
	ctx := context.Background()
	if err := repo.MarkSeen(ctx, 7, []int64{1, 3, 5}); err != nil {
		t.Fatal(err)
	}
	got, err := repo.SeenAmong(ctx, 7, []int64{1, 2, 3, 4, 5, 6})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || !got[1] || !got[3] || !got[5] {
		t.Fatalf("SeenAmong = %v, want {1,3,5}", got)
	}
	none, err := repo.SeenAmong(ctx, 8, []int64{1, 2})
	if err != nil || len(none) != 0 {
		t.Fatalf("a user with no history: %v, %v", none, err)
	}
}

// L-s09-dry：修复前曝光记录只增不减、永不过期。现在每次写入都按容量裁剪，并给 key 设上过期时间。
func TestMarkSeenTrimsAndExpires(t *testing.T) {
	repo, mr := newSeenRepo(t)
	repo.SetLimits(time.Hour, 10)
	ctx := context.Background()
	for i := int64(1); i <= 25; i++ {
		if err := repo.MarkSeen(ctx, 7, []int64{i}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond) // 曝光时间是毫秒，让每个视频的分数不同
	}
	members, err := mr.ZMembers(seenKey(7))
	if err != nil {
		t.Fatal(err)
	}
	if len(members) != 10 || members[0] != "16" {
		t.Fatalf("kept %d members starting at %v, want the newest 10 (16..25)", len(members), members)
	}
	if ttl := mr.TTL(seenKey(7)); ttl <= 0 || ttl > time.Hour {
		t.Fatalf("key TTL = %v, want about 1h", ttl)
	}

	// 超过保留时长的成员会在下一次写入时被删掉
	old := strconv.FormatInt(time.Now().Add(-2*time.Hour).UnixMilli(), 10)
	if _, err := mr.ZAdd(seenKey(7), mustFloat(old), "999"); err != nil {
		t.Fatal(err)
	}
	if err := repo.MarkSeen(ctx, 7, []int64{26}); err != nil {
		t.Fatal(err)
	}
	got, _ := repo.SeenAmong(ctx, 7, []int64{999})
	if got[999] {
		t.Fatal("a member older than the TTL survived")
	}
}

func mustFloat(s string) float64 {
	f, _ := strconv.ParseFloat(s, 64)
	return f
}
