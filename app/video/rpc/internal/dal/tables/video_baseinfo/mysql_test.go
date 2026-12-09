package video_baseinfo

import (
	"context"
	"fmt"
	"testing"
	"time"

	"go_zero-tiktok/pkg/testutil"
)

func newVideo(videoID, authorID int64, title, desc string) *VideoBaseinfo {
	return &VideoBaseinfo{
		VideoID:        videoID,
		AuthorID:       authorID,
		VideoObjectKey: fmt.Sprintf("videos/%d/%d/video.mp4", authorID, videoID),
		CoverObjectKey: fmt.Sprintf("covers/%d/%d/cover.jpg", authorID, videoID),
		Title:          title,
		Description:    desc,
	}
}

// TestCreateVideo_Idempotency 相同 video_id 重复发布应幂等成功并保留首条内容
func TestCreateVideo_Idempotency(t *testing.T) {
	db := testutil.NewTestDB(t)
	ctx := context.Background()

	testutil.AssertNoErr(t, CreateVideo(ctx, db, newVideo(1, 100, "标题A", "描述")))
	err := CreateVideo(ctx, db, newVideo(1, 999, "另一个标题", "另一个描述"))
	testutil.AssertNoErr(t, err)

	var count int64
	_ = db.Model(&VideoBaseinfo{}).Count(&count)
	testutil.AssertEqual(t, count, int64(1))

	var v VideoBaseinfo
	_ = db.Where("video_id = ?", 1).First(&v)
	testutil.AssertEqual(t, v.Title, "标题A")
	testutil.AssertEqual(t, v.AuthorID, int64(100))
}

// TestGetVideosByIDs 表驱动：按 ID 批量查询（空集合 / 顺序与集合一致性）
func TestGetVideosByIDs(t *testing.T) {
	t.Run("空集合返回空", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		videos, err := GetVideosByIDs(context.Background(), db, []int64{})
		testutil.AssertNoErr(t, err)
		testutil.AssertEqual(t, int64(len(videos)), int64(0))
	})

	t.Run("按传入顺序返回", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		ctx := context.Background()
		testutil.AssertNoErr(t, CreateVideo(ctx, db, newVideo(1, 100, "A", "")))
		testutil.AssertNoErr(t, CreateVideo(ctx, db, newVideo(2, 100, "B", "")))
		testutil.AssertNoErr(t, CreateVideo(ctx, db, newVideo(3, 100, "C", "")))

		videos, err := GetVideosByIDs(ctx, db, []int64{3, 1, 2})
		testutil.AssertNoErr(t, err)
		testutil.AssertEqual(t, int64(len(videos)), int64(3))
		if videos[0].VideoID != 3 || videos[1].VideoID != 1 || videos[2].VideoID != 2 {
			t.Fatalf("order not preserved: %v", []int64{videos[0].VideoID, videos[1].VideoID, videos[2].VideoID})
		}
	})
}

// TestGetVideosByAuthorID_CursorPath 作者视频列表游标分页
func TestGetVideosByAuthorID_CursorPath(t *testing.T) {
	db := testutil.NewTestDB(t)
	ctx := context.Background()
	for i := int64(1); i <= 5; i++ {
		testutil.AssertNoErr(t, CreateVideo(ctx, db, newVideo(100+i, 500, "t", "")))
	}

	page1, total, err := GetVideosByAuthorID(ctx, db, 500, 1, 2)
	testutil.AssertNoErr(t, err)
	testutil.AssertEqual(t, total, int64(5))
	testutil.AssertEqual(t, int64(len(page1)), int64(2))

	page2, _, err := GetVideosByAuthorID(ctx, db, 500, 2, 2)
	testutil.AssertNoErr(t, err)
	testutil.AssertEqual(t, int64(len(page2)), int64(2))

	page3, _, err := GetVideosByAuthorID(ctx, db, 500, 3, 2)
	testutil.AssertNoErr(t, err)
	testutil.AssertEqual(t, int64(len(page3)), int64(1))
}

// TestSearchVideosByKeyword 表驱动：关键词搜索（匹配 / 空关键词返回全部）
func TestSearchVideosByKeyword(t *testing.T) {
	tests := []struct {
		name      string
		keyword   string
		wantTotal int64
	}{
		{"匹配小猫", "小猫", 2},
		{"空关键词返回全部", "", 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := testutil.NewTestDB(t)
			ctx := context.Background()
			testutil.AssertNoErr(t, CreateVideo(ctx, db, newVideo(1, 100, "小猫钓鱼", "可爱")))
			testutil.AssertNoErr(t, CreateVideo(ctx, db, newVideo(2, 100, "小狗跑步", "快乐")))
			testutil.AssertNoErr(t, CreateVideo(ctx, db, newVideo(3, 100, "小猫睡觉", "安静")))

			videos, total, err := SearchVideosByKeyword(ctx, db, tt.keyword, 1, 10)
			testutil.AssertNoErr(t, err)
			testutil.AssertEqual(t, total, tt.wantTotal)
			testutil.AssertEqual(t, int64(len(videos)), tt.wantTotal)
		})
	}
}

// TestGetVideoByLastTime_CursorPath 时间游标分页与非法时间
func TestGetVideoByLastTime_CursorPath(t *testing.T) {
	t.Run("游标翻页", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		ctx := context.Background()
		for i := int64(1); i <= 5; i++ {
			testutil.AssertNoErr(t, CreateVideo(ctx, db, newVideo(100+i, 500, "t", "")))
		}

		page1, total, err := GetVideoByLastTime(ctx, db, "", 1, 2)
		testutil.AssertNoErr(t, err)
		testutil.AssertEqual(t, total, int64(5))
		testutil.AssertEqual(t, int64(len(page1)), int64(2))

		last := page1[len(page1)-1]
		page2, _, err := GetVideoByLastTime(ctx, db, last.CreatedAt.Format("2006-01-02 15:04:05.000"), 1, 2)
		testutil.AssertNoErr(t, err)
		if int64(len(page2)) == 0 {
			t.Fatal("expected more videos via cursor")
		}
	})

	t.Run("非法时间报错", func(t *testing.T) {
		db := testutil.NewTestDB(t)
		_, _, err := GetVideoByLastTime(context.Background(), db, "not-a-time", 1, 10)
		testutil.AssertErr(t, err)
	})
}

// TestGetVideosByCursor_PagesToTheEnd 按 (created_at, video_id) 游标一页页翻到底（L-s08-cursor）。
// 修复前参数是毫秒整数，和 DATETIME 列比较：MySQL 转不成日期，SQLite 里整数永远小于文本，
// 两边都是第二页起返回空。这里还放了同一毫秒发布的几个视频，检查 video_id 精断。
func TestGetVideosByCursor_PagesToTheEnd(t *testing.T) {
	db := testutil.NewTestDB(t)
	ctx := context.Background()
	base := time.UnixMilli(1796700000123)
	for i := int64(1); i <= 7; i++ {
		v := newVideo(i, 100, fmt.Sprintf("v%d", i), "")
		v.CreatedAt = base.Add(time.Duration(i/2) * time.Millisecond) // 2、3 同一毫秒，4、5 同一毫秒……
		testutil.AssertNoErr(t, CreateVideo(ctx, db, v))
	}

	var got []int64
	var beforeMs, beforeID int64
	for page := 0; page < 10; page++ {
		videos, err := GetVideosByCursor(ctx, db, beforeMs, beforeID, 3)
		testutil.AssertNoErr(t, err)
		if len(videos) == 0 {
			break
		}
		for _, v := range videos {
			got = append(got, v.VideoID)
		}
		last := videos[len(videos)-1]
		beforeMs, beforeID = last.CreatedAt.UnixMilli(), last.VideoID
	}
	testutil.AssertEqual(t, fmt.Sprint(got), "[7 6 5 4 3 2 1]")
}
