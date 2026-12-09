package user_baseinfo

import (
	"context"
	"sync"
	"testing"

	"go_zero-tiktok/pkg/testutil"
	"go_zero-tiktok/pkg/xerr"
)

// 两个注册请求都通过了“先查后插”，后插入的那个撞唯一索引：应该是业务错误，而不是系统繁忙
func TestCreateUser_DuplicateUsername(t *testing.T) {
	db := testutil.NewTestDB(t)
	ctx := context.Background()

	testutil.AssertNoErr(t, CreateUser(ctx, db, &UserBaseinfo{UserID: 1, Username: "alice", Password: "x", PhotoURL: "", Status: 1}))
	err := CreateUser(ctx, db, &UserBaseinfo{UserID: 2, Username: "alice", Password: "y", PhotoURL: "", Status: 1})
	testutil.AssertInvalidParam(t, err)
}

// 真并发：N 个 goroutine 同时注册同一个用户名，只能成功一个，其余都是 InvalidParam
func TestCreateUser_ConcurrentSameUsername(t *testing.T) {
	db := testutil.NewTestDB(t)
	ctx := context.Background()

	const n = 8
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = CreateUser(ctx, db, &UserBaseinfo{UserID: int64(100 + i), Username: "bob", Password: "x", PhotoURL: "", Status: 1})
		}(i)
	}
	wg.Wait()

	ok, dup := 0, 0
	for _, err := range errs {
		switch ce, isCode := err.(*xerr.CodeError); {
		case err == nil:
			ok++
		case isCode && ce.Code == xerr.InvalidParam:
			dup++
		default:
			// SQLite 单写者，并发写可能返回 SQLITE_BUSY；这类不算本测试关心的结果
			t.Logf("other error: %v", err)
		}
	}
	if ok != 1 {
		t.Fatalf("ok = %d, want exactly 1 (dup=%d)", ok, dup)
	}
}

// 软删的唯一索引 (username, status)：同一个用户名被删第二次时会撞索引。这条记录的是现状（L-s04-softdelete）。
func TestDeleteUserByID_SecondDeleteOfSameUsernameFails(t *testing.T) {
	db := testutil.NewTestDB(t)
	ctx := context.Background()

	testutil.AssertNoErr(t, CreateUser(ctx, db, &UserBaseinfo{UserID: 1, Username: "carol", Password: "x", Status: 1}))
	testutil.AssertNoErr(t, DeleteUserByID(ctx, db, 1))
	// 删除后同名可以重新注册
	testutil.AssertNoErr(t, CreateUser(ctx, db, &UserBaseinfo{UserID: 2, Username: "carol", Password: "x", Status: 1}))
	// 但再删一次就会撞 (carol, 0)
	if err := DeleteUserByID(ctx, db, 2); err == nil {
		t.Fatal("expected unique violation on second soft delete; if this passes, the schema has been fixed — update the test")
	}
}

// s05：登录时把旧哈希升级成新格式。WHERE 带上旧哈希，期间密码被改过就不覆盖。
func TestUpdatePasswordHash_OnlyReplacesExpectedHash(t *testing.T) {
	db := testutil.NewTestDB(t)
	ctx := context.Background()
	testutil.AssertNoErr(t, CreateUser(ctx, db, &UserBaseinfo{UserID: 1, Username: "carol", Password: "old", PhotoURL: "", Status: 1}))

	ok, err := UpdatePasswordHash(ctx, db, 1, "stale", "new-1")
	testutil.AssertNoErr(t, err)
	if ok {
		t.Fatal("replaced a hash that did not match")
	}

	ok, err = UpdatePasswordHash(ctx, db, 1, "old", "new-2")
	testutil.AssertNoErr(t, err)
	if !ok {
		t.Fatal("matching hash was not replaced")
	}
	u, err := GetUserByID(ctx, db, 1)
	testutil.AssertNoErr(t, err)
	if u.Password != "new-2" {
		t.Fatalf("password = %q, want new-2", u.Password)
	}
}
