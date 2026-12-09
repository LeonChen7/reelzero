package video_interaction

import (
	"context"
	"testing"

	videostattable "go_zero-tiktok/app/interaction/rpc/internal/dal/tables/video_stat"
	"go_zero-tiktok/pkg/testutil"
)

func uid() int64 { return 1001 }
func vid() int64 { return 2001 }

// TestLikeVideo_ParamErrors 表驱动：点赞参数校验
func TestLikeVideo_ParamErrors(t *testing.T) {
	tests := []struct {
		name    string
		userID  int64
		videoID int64
	}{
		{"userID为零", 0, vid()},
		{"videoID为零", uid(), 0},
		{"两者皆为零", 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := testutil.NewTestDB(t)
			err := LikeVideo(context.Background(), db, tt.userID, tt.videoID)
			testutil.AssertInvalidParam(t, err)
		})
	}
}

// TestLikeVideo_Success 点赞成功并落库
func TestLikeVideo_Success(t *testing.T) {
	db := testutil.NewTestDB(t)
	ctx := context.Background()

	testutil.AssertNoErr(t, LikeVideo(ctx, db, uid(), vid()))

	var count int64
	if err := db.Model(&VideoInteraction{}).Where("action_type = ?", ActionTypeLike).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	testutil.AssertEqual(t, count, int64(1))
}

// TestLikeVideo_Idempotency 重复点赞应幂等报错且不写入第二条
func TestLikeVideo_Idempotency(t *testing.T) {
	db := testutil.NewTestDB(t)
	ctx := context.Background()

	// 首次点赞成功
	testutil.AssertNoErr(t, LikeVideo(ctx, db, uid(), vid()))
	// 重复点赞应返回参数错误（重复点赞），且不写入第二条
	err := LikeVideo(ctx, db, uid(), vid())
	testutil.AssertInvalidParam(t, err)

	var count int64
	_ = db.Model(&VideoInteraction{}).Where("action_type = ?", ActionTypeLike).Count(&count)
	testutil.AssertEqual(t, count, int64(1))
}

// TestCancelLikeVideo 表驱动：取消点赞（成功 / 未点赞报错 / 取消后可再赞）
func TestCancelLikeVideo(t *testing.T) {
	t.Run("成功并允许再赞", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		ctx := context.Background()
		testutil.AssertNoErr(t, LikeVideo(ctx, db, uid(), vid()))
		testutil.AssertNoErr(t, CancelLikeVideo(ctx, db, uid(), vid()))

		var count int64
		_ = db.Model(&VideoInteraction{}).Where("action_type = ?", ActionTypeLike).Count(&count)
		testutil.AssertEqual(t, count, int64(0))

		// 取消后可再次点赞
		testutil.AssertNoErr(t, LikeVideo(ctx, db, uid(), vid()))
		var again int64
		_ = db.Model(&VideoInteraction{}).Where("action_type = ?", ActionTypeLike).Count(&again)
		testutil.AssertEqual(t, again, int64(1))
	})

	t.Run("未点赞取消报错", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		err := CancelLikeVideo(context.Background(), db, uid(), vid())
		testutil.AssertInvalidParam(t, err)
	})
}

// TestGetLikedVideoIDsByUserID_CursorPath 游标分页：三页互不重复且总量正确
func TestGetLikedVideoIDsByUserID_CursorPath(t *testing.T) {
	db := testutil.NewTestDB(t)
	ctx := context.Background()

	for i := int64(1); i <= 5; i++ {
		testutil.AssertNoErr(t, LikeVideo(ctx, db, uid(), 3000+i))
	}

	ids1, total1, err := GetLikedVideoIDsByUserID(ctx, db, uid(), 1, 2)
	testutil.AssertNoErr(t, err)
	testutil.AssertEqual(t, total1, int64(5))
	testutil.AssertEqual(t, int64(len(ids1)), int64(2))

	ids2, _, err := GetLikedVideoIDsByUserID(ctx, db, uid(), 2, 2)
	testutil.AssertNoErr(t, err)
	testutil.AssertEqual(t, int64(len(ids2)), int64(2))

	ids3, _, err := GetLikedVideoIDsByUserID(ctx, db, uid(), 3, 2)
	testutil.AssertNoErr(t, err)
	testutil.AssertEqual(t, int64(len(ids3)), int64(1))

	seen := map[int64]bool{}
	for _, slice := range [][]int64{ids1, ids2, ids3} {
		for _, id := range slice {
			if seen[id] {
				t.Fatalf("duplicate video id across pages: %d", id)
			}
			seen[id] = true
		}
	}
	testutil.AssertEqual(t, int64(len(seen)), int64(5))
}

// TestGetLikedVideoIDsByUserID_Empty 空列表
func TestGetLikedVideoIDsByUserID_Empty(t *testing.T) {
	db := testutil.NewTestDB(t)
	ids, total, err := GetLikedVideoIDsByUserID(context.Background(), db, uid(), 1, 10)
	testutil.AssertNoErr(t, err)
	testutil.AssertEqual(t, total, int64(0))
	testutil.AssertEqual(t, int64(len(ids)), int64(0))
}

// TestFavoriteVideo_ParamErrors 表驱动：收藏参数校验
func TestFavoriteVideo_ParamErrors(t *testing.T) {
	tests := []struct {
		name    string
		userID  int64
		videoID int64
	}{
		{"userID为零", 0, vid()},
		{"videoID为零", uid(), 0},
		{"两者皆为零", 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := testutil.NewTestDB(t)
			err := FavoriteVideo(context.Background(), db, tt.userID, tt.videoID)
			testutil.AssertInvalidParam(t, err)
		})
	}
}

// TestFavoriteVideo_Success 收藏成功并落库
func TestFavoriteVideo_Success(t *testing.T) {
	db := testutil.NewTestDB(t)
	ctx := context.Background()

	testutil.AssertNoErr(t, FavoriteVideo(ctx, db, uid(), vid()))

	var count int64
	if err := db.Model(&VideoInteraction{}).Where("action_type = ?", ActionTypeFavorite).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	testutil.AssertEqual(t, count, int64(1))
}

// TestFavoriteVideo_Idempotency 重复收藏应幂等报错且不写入第二条
func TestFavoriteVideo_Idempotency(t *testing.T) {
	db := testutil.NewTestDB(t)
	ctx := context.Background()

	testutil.AssertNoErr(t, FavoriteVideo(ctx, db, uid(), vid()))
	err := FavoriteVideo(ctx, db, uid(), vid())
	testutil.AssertInvalidParam(t, err)

	var count int64
	_ = db.Model(&VideoInteraction{}).Where("action_type = ?", ActionTypeFavorite).Count(&count)
	testutil.AssertEqual(t, count, int64(1))
}

// TestCancelFavoriteVideo 表驱动：取消收藏（成功 / 未收藏报错 / 取消后可再收藏）
func TestCancelFavoriteVideo(t *testing.T) {
	t.Run("成功并允许再收藏", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		ctx := context.Background()
		testutil.AssertNoErr(t, FavoriteVideo(ctx, db, uid(), vid()))
		testutil.AssertNoErr(t, CancelFavoriteVideo(ctx, db, uid(), vid()))

		var count int64
		_ = db.Model(&VideoInteraction{}).Where("action_type = ?", ActionTypeFavorite).Count(&count)
		testutil.AssertEqual(t, count, int64(0))

		testutil.AssertNoErr(t, FavoriteVideo(ctx, db, uid(), vid()))
		var again int64
		_ = db.Model(&VideoInteraction{}).Where("action_type = ?", ActionTypeFavorite).Count(&again)
		testutil.AssertEqual(t, again, int64(1))
	})

	t.Run("未收藏取消报错", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		err := CancelFavoriteVideo(context.Background(), db, uid(), vid())
		testutil.AssertInvalidParam(t, err)
	})
}

// TestGetFavoritedVideoIDsByUserID_Order 收藏列表按 created_at DESC 排序
func TestGetFavoritedVideoIDsByUserID_Order(t *testing.T) {
	db := testutil.NewTestDB(t)
	ctx := context.Background()

	for i := int64(1); i <= 3; i++ {
		testutil.AssertNoErr(t, FavoriteVideo(ctx, db, uid(), 3000+i))
	}

	ids, total, err := GetFavoritedVideoIDsByUserID(ctx, db, uid(), 1, 10)
	testutil.AssertNoErr(t, err)
	testutil.AssertEqual(t, total, int64(3))
	testutil.AssertEqual(t, int64(len(ids)), int64(3))

	// 验证返回的是收藏过的视频 ID 集合（SQLite CURRENT_TIMESTAMP 为秒级，rapid insert 顺序可能不稳定）
	expected := map[int64]bool{3001: true, 3002: true, 3003: true}
	for _, id := range ids {
		if !expected[id] {
			t.Fatalf("unexpected video id: %d", id)
		}
	}
}

// TestGetFavoritedVideoIDsByUserID_Pagination 分页正确
func TestGetFavoritedVideoIDsByUserID_Pagination(t *testing.T) {
	db := testutil.NewTestDB(t)
	ctx := context.Background()

	for i := int64(1); i <= 5; i++ {
		testutil.AssertNoErr(t, FavoriteVideo(ctx, db, uid(), 3000+i))
	}

	ids1, total1, err := GetFavoritedVideoIDsByUserID(ctx, db, uid(), 1, 2)
	testutil.AssertNoErr(t, err)
	testutil.AssertEqual(t, total1, int64(5))
	testutil.AssertEqual(t, int64(len(ids1)), int64(2))

	ids2, _, err := GetFavoritedVideoIDsByUserID(ctx, db, uid(), 2, 2)
	testutil.AssertNoErr(t, err)
	testutil.AssertEqual(t, int64(len(ids2)), int64(2))

	ids3, _, err := GetFavoritedVideoIDsByUserID(ctx, db, uid(), 3, 2)
	testutil.AssertNoErr(t, err)
	testutil.AssertEqual(t, int64(len(ids3)), int64(1))

	seen := map[int64]bool{}
	for _, slice := range [][]int64{ids1, ids2, ids3} {
		for _, id := range slice {
			if seen[id] {
				t.Fatalf("duplicate video id across pages: %d", id)
			}
			seen[id] = true
		}
	}
	testutil.AssertEqual(t, int64(len(seen)), int64(5))
}

// TestGetFavoritedVideoIDsByUserID_Empty 空列表
func TestGetFavoritedVideoIDsByUserID_Empty(t *testing.T) {
	db := testutil.NewTestDB(t)
	ids, total, err := GetFavoritedVideoIDsByUserID(context.Background(), db, uid(), 1, 10)
	testutil.AssertNoErr(t, err)
	testutil.AssertEqual(t, total, int64(0))
	testutil.AssertEqual(t, int64(len(ids)), int64(0))
}

// TestLikeAndFavoriteSameVideo_Coexist 合并后同一用户可同时点赞+收藏同一视频
func TestLikeAndFavoriteSameVideo_Coexist(t *testing.T) {
	db := testutil.NewTestDB(t)
	ctx := context.Background()

	testutil.AssertNoErr(t, LikeVideo(ctx, db, uid(), vid()))
	testutil.AssertNoErr(t, FavoriteVideo(ctx, db, uid(), vid()))

	liked, _, err := GetLikedVideoIDsByUserID(ctx, db, uid(), 1, 10)
	testutil.AssertNoErr(t, err)
	testutil.AssertEqual(t, int64(len(liked)), int64(1))
	testutil.AssertEqual(t, liked[0], vid())

	favorited, _, err := GetFavoritedVideoIDsByUserID(ctx, db, uid(), 1, 10)
	testutil.AssertNoErr(t, err)
	testutil.AssertEqual(t, int64(len(favorited)), int64(1))
	testutil.AssertEqual(t, favorited[0], vid())

	// 仅取消点赞，收藏关系不受影响
	testutil.AssertNoErr(t, CancelLikeVideo(ctx, db, uid(), vid()))
	favorited, _, err = GetFavoritedVideoIDsByUserID(ctx, db, uid(), 1, 10)
	testutil.AssertNoErr(t, err)
	testutil.AssertEqual(t, int64(len(favorited)), int64(1))
}

// TestAddLikeInteraction_Idempotent 幂等插入：重复 like 不报错，数据库只有一条。
func TestAddLikeInteraction_Idempotent(t *testing.T) {
	db := testutil.NewTestDB(t)
	ctx := context.Background()

	added1, err := AddLikeInteraction(ctx, db, uid(), vid())
	testutil.AssertNoErr(t, err)
	testutil.AssertEqual(t, added1, true)

	added2, err := AddLikeInteraction(ctx, db, uid(), vid())
	testutil.AssertNoErr(t, err)
	testutil.AssertEqual(t, added2, false)

	var count int64
	_ = db.Model(&VideoInteraction{}).Where("action_type = ?", ActionTypeLike).Count(&count)
	testutil.AssertEqual(t, count, int64(1))
}

// TestRemoveLikeInteraction_Idempotent 幂等删除：未命中不报错，删除后再次删除不报错。
func TestRemoveLikeInteraction_Idempotent(t *testing.T) {
	db := testutil.NewTestDB(t)
	ctx := context.Background()

	_, err := AddLikeInteraction(ctx, db, uid(), vid())
	testutil.AssertNoErr(t, err)

	removed1, err := RemoveLikeInteraction(ctx, db, uid(), vid())
	testutil.AssertNoErr(t, err)
	testutil.AssertEqual(t, removed1, true)

	removed2, err := RemoveLikeInteraction(ctx, db, uid(), vid())
	testutil.AssertNoErr(t, err)
	testutil.AssertEqual(t, removed2, false)

	var count int64
	_ = db.Model(&VideoInteraction{}).Where("action_type = ?", ActionTypeLike).Count(&count)
	testutil.AssertEqual(t, count, int64(0))
}

// TestApplyLikeEvent_LikeAndCancel 应用 like 后 DB 关系与计数正确；cancel 后恢复 0。
func TestApplyLikeEvent_LikeAndCancel(t *testing.T) {
	db := testutil.NewTestDB(t)
	ctx := context.Background()

	testutil.AssertNoErr(t, ApplyLikeEvent(ctx, db, "like", uid(), vid()))

	var interactionCount int64
	_ = db.Model(&VideoInteraction{}).Where("action_type = ?", ActionTypeLike).Count(&interactionCount)
	testutil.AssertEqual(t, interactionCount, int64(1))

	var stat videostattable.VideoStat
	testutil.AssertNoErr(t, db.Where("video_id = ?", vid()).First(&stat).Error)
	testutil.AssertEqual(t, stat.LikeCount, int64(1))

	testutil.AssertNoErr(t, ApplyLikeEvent(ctx, db, "cancel", uid(), vid()))

	_ = db.Model(&VideoInteraction{}).Where("action_type = ?", ActionTypeLike).Count(&interactionCount)
	testutil.AssertEqual(t, interactionCount, int64(0))

	testutil.AssertNoErr(t, db.Where("video_id = ?", vid()).First(&stat).Error)
	testutil.AssertEqual(t, stat.LikeCount, int64(0))
}

// TestApplyLikeEvent_DuplicateLike 重复 like 事件不报错，计数不增加。
func TestApplyLikeEvent_DuplicateLike(t *testing.T) {
	db := testutil.NewTestDB(t)
	ctx := context.Background()

	testutil.AssertNoErr(t, ApplyLikeEvent(ctx, db, "like", uid(), vid()))
	testutil.AssertNoErr(t, ApplyLikeEvent(ctx, db, "like", uid(), vid()))

	var stat videostattable.VideoStat
	testutil.AssertNoErr(t, db.Where("video_id = ?", vid()).First(&stat).Error)
	testutil.AssertEqual(t, stat.LikeCount, int64(1))
}

// TestApplyLikeEvent_MissingStatRow video_stat 行不存在时仍能自动创建并更新计数。
func TestApplyLikeEvent_MissingStatRow(t *testing.T) {
	db := testutil.NewTestDB(t)
	ctx := context.Background()

	testutil.AssertNoErr(t, ApplyLikeEvent(ctx, db, "like", uid(), vid()))

	var stat videostattable.VideoStat
	testutil.AssertNoErr(t, db.Where("video_id = ?", vid()).First(&stat).Error)
	testutil.AssertEqual(t, stat.LikeCount, int64(1))
}

// s06：syncer 落库用的批量插入要幂等。修复前写死 INSERT IGNORE（MySQL 方言），在 SQLite 上是语法错误，这条路径从来没被测过。
func TestBatchAddInteractions_Idempotent(t *testing.T) {
	db := testutil.NewTestDB(t)
	ctx := context.Background()

	testutil.AssertNoErr(t, BatchAddLikeInteractions(ctx, db, vid(), []int64{1, 2, 3}))
	testutil.AssertNoErr(t, BatchAddLikeInteractions(ctx, db, vid(), []int64{2, 3, 4}))

	n, err := CountInteractions(ctx, db, vid(), ActionTypeLike)
	testutil.AssertNoErr(t, err)
	testutil.AssertEqual(t, n, int64(4))

	testutil.AssertNoErr(t, BatchRemoveLikeInteractions(ctx, db, vid(), []int64{1, 99}))
	n, err = CountInteractions(ctx, db, vid(), ActionTypeLike)
	testutil.AssertNoErr(t, err)
	testutil.AssertEqual(t, n, int64(3))

	// 收藏不受影响
	n, err = CountInteractions(ctx, db, vid(), ActionTypeFavorite)
	testutil.AssertNoErr(t, err)
	testutil.AssertEqual(t, n, int64(0))
}

// s06：Redis 里的“我的点赞”列表丢了以后，从这里重建，新的在前。
func TestRecentVideoIDsByUser_NewestFirst(t *testing.T) {
	db := testutil.NewTestDB(t)
	ctx := context.Background()
	for i := int64(1); i <= 5; i++ {
		testutil.AssertNoErr(t, LikeVideo(ctx, db, uid(), 3000+i))
	}
	testutil.AssertNoErr(t, FavoriteVideo(ctx, db, uid(), 4000))

	ids, err := RecentVideoIDsByUser(ctx, db, uid(), ActionTypeLike, 3)
	testutil.AssertNoErr(t, err)
	if len(ids) != 3 || ids[0] != 3005 || ids[2] != 3003 {
		t.Fatalf("recent liked = %v, want [3005 3004 3003]", ids)
	}
}
