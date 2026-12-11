package playback_qos_reports

import (
	"context"
	"testing"
	"time"

	"go_zero-tiktok/pkg/testutil"
)

func newReport(userID, videoID int64, idempotencyKey string) *PlaybackQoSReport {
	return &PlaybackQoSReport{
		UserID:         userID,
		VideoID:        videoID,
		ReportData:     `{"event_type":"complete","duration_ms":1000}`,
		IdempotencyKey: idempotencyKey,
	}
}

// TestCreateReport 正常写入一条上报记录
func TestCreateReport(t *testing.T) {
	db := testutil.NewTestDB(t)
	ctx := context.Background()

	testutil.AssertNoErr(t, CreateReport(ctx, db, newReport(1, 100, "key-1")))

	reports, err := GetReportsByVideoID(ctx, db, 100, 1, 10)
	testutil.AssertNoErr(t, err)
	testutil.AssertEqual(t, int64(len(reports)), int64(1))
	testutil.AssertEqual(t, reports[0].IdempotencyKey, "key-1")
}

// TestCreateReport_DuplicateIdempotencyKey 相同 (user_id, idempotency_key) 重复写入应被数据库拒绝
func TestCreateReport_DuplicateIdempotencyKey(t *testing.T) {
	db := testutil.NewTestDB(t)
	ctx := context.Background()

	testutil.AssertNoErr(t, CreateReport(ctx, db, newReport(1, 100, "key-1")))

	err := CreateReport(ctx, db, newReport(1, 200, "key-1"))
	if err == nil {
		t.Fatalf("expected duplicate key error, got nil")
	}
}

// TestGetReportsByVideoID 按 video_id 分页查询
func TestGetReportsByVideoID(t *testing.T) {
	db := testutil.NewTestDB(t)
	ctx := context.Background()

	for i := int64(1); i <= 3; i++ {
		testutil.AssertNoErr(t, CreateReport(ctx, db, newReport(i, 100, "key-"+string(rune('0'+i)))))
	}

	reports, err := GetReportsByVideoID(ctx, db, 100, 1, 2)
	testutil.AssertNoErr(t, err)
	testutil.AssertEqual(t, int64(len(reports)), int64(2))
}

// TestGetReportsAfterID 按 id 游标读取
func TestGetReportsAfterID(t *testing.T) {
	db := testutil.NewTestDB(t)
	ctx := context.Background()

	for i := int64(1); i <= 3; i++ {
		testutil.AssertNoErr(t, CreateReport(ctx, db, newReport(i, 100, "key-"+string(rune('0'+i)))))
	}

	reports, err := GetReportsAfterID(ctx, db, 1, 10)
	testutil.AssertNoErr(t, err)
	testutil.AssertEqual(t, int64(len(reports)), int64(2))
}

// TestGetReportsByVideoIDs 批量按视频读取
func TestGetReportsByVideoIDs(t *testing.T) {
	db := testutil.NewTestDB(t)
	ctx := context.Background()

	testutil.AssertNoErr(t, CreateReport(ctx, db, newReport(1, 100, "key-1")))
	testutil.AssertNoErr(t, CreateReport(ctx, db, newReport(2, 200, "key-2")))

	reports, err := GetReportsByVideoIDs(ctx, db, []int64{100}, time.Now().Add(-time.Hour))
	testutil.AssertNoErr(t, err)
	testutil.AssertEqual(t, int64(len(reports)), int64(1))
	testutil.AssertEqual(t, reports[0].VideoID, int64(100))
}

// 只读 since 之后的上报，40 天前那条不该被读出来。
func TestGetReportsByVideoIDsSkipsReportsBeforeSince(t *testing.T) {
	db := testutil.NewTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC()

	old := newReport(1, 100, "key-old")
	old.CreatedAt = now.Add(-40 * 24 * time.Hour)
	testutil.AssertNoErr(t, CreateReport(ctx, db, old))
	fresh := newReport(2, 100, "key-new")
	fresh.CreatedAt = now.Add(-time.Hour)
	testutil.AssertNoErr(t, CreateReport(ctx, db, fresh))

	reports, err := GetReportsByVideoIDs(ctx, db, []int64{100}, now.Add(-30*24*time.Hour))
	testutil.AssertNoErr(t, err)
	testutil.AssertEqual(t, int64(len(reports)), int64(1))
	testutil.AssertEqual(t, reports[0].IdempotencyKey, "key-new")
}
