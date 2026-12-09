package svc

import (
	"context"
	"errors"
	"sync"
	"testing"

	userdomain "go_zero-tiktok/app/user/rpc/internal/domain"
	"go_zero-tiktok/pkg/xerr"

	"github.com/alicebob/miniredis/v2"
	"github.com/zeromicro/go-zero/core/stores/redis"
)

const testSecret = "s05-test-secret"

// 用真实的 TokenAdapter + 内存 Redis（miniredis）走一遍刷新，覆盖 domain 和 adapter 之间的接缝。
// 修复前 ParseToken 返回 interface{}，domain 断言成一个没人实现的接口，这里第一步就会拿到「无效的刷新令牌」。
func newAuth(t *testing.T) (*userdomain.AuthService, *TokenAdapter, *redis.Redis) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.MustNewRedis(redis.RedisConf{Host: mr.Addr(), Type: redis.NodeType})
	ta := &TokenAdapter{}
	return userdomain.NewAuthService(nil, ta, nil, testSecret, rdb), ta, rdb
}

func issueRefresh(t *testing.T, ta *TokenAdapter, rdb *redis.Redis, userID int64) string {
	t.Helper()
	rt, err := ta.GenerateRefreshToken(testSecret, userID)
	if err != nil {
		t.Fatal(err)
	}
	if err := ta.SaveRefreshToken(context.Background(), rdb, rt, userID); err != nil {
		t.Fatal(err)
	}
	return rt
}

func isUnauthorized(err error) bool {
	var ce *xerr.CodeError
	return errors.As(err, &ce) && ce.Code == xerr.Unauthorized
}

func TestRefreshTokenRoundTrip(t *testing.T) {
	auth, ta, rdb := newAuth(t)
	ctx := context.Background()
	rt := issueRefresh(t, ta, rdb, 42)

	access, rt2, err := auth.RefreshToken(ctx, rt)
	if err != nil {
		t.Fatalf("refresh with a valid token failed: %v", err)
	}
	if access == "" || rt2 == "" || rt2 == rt {
		t.Fatalf("expected a new token pair, got access=%q refresh=%q", access, rt2)
	}

	// 旧 token 已经被消费，再用一次必须失败
	if _, _, err := auth.RefreshToken(ctx, rt); !isUnauthorized(err) {
		t.Fatalf("replaying a used refresh token: got %v, want Unauthorized", err)
	}
	// 新 token 可以继续用
	if _, _, err := auth.RefreshToken(ctx, rt2); err != nil {
		t.Fatalf("refresh with the rotated token failed: %v", err)
	}
}

func TestAccessTokenCannotRefresh(t *testing.T) {
	auth, ta, _ := newAuth(t)
	at, _ := ta.GenerateAccessToken(testSecret, 42)
	if _, _, err := auth.RefreshToken(context.Background(), at); !isUnauthorized(err) {
		t.Fatalf("access token used as refresh token: got %v, want Unauthorized", err)
	}
}

// 同一个 refresh token 被 16 个请求同时拿去刷新，只能成功一次。
// 修复前是 GET 再 DEL+SET，多个请求都能在别人 DEL 之前 GET 到。
func TestConcurrentRefreshSucceedsOnce(t *testing.T) {
	auth, ta, rdb := newAuth(t)
	rt := issueRefresh(t, ta, rdb, 7)

	const n = 16
	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, _, errs[i] = auth.RefreshToken(context.Background(), rt)
		}(i)
	}
	close(start)
	wg.Wait()

	ok := 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case !isUnauthorized(err):
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if ok != 1 {
		t.Fatalf("%d of %d concurrent refreshes succeeded, want exactly 1", ok, n)
	}
}
