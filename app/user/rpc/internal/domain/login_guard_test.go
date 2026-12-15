package user_service

import (
	"context"
	"errors"
	"testing"

	types "go_zero-tiktok/pkg/contract"
	"go_zero-tiktok/pkg/xerr"

	"github.com/alicebob/miniredis/v2"
	"github.com/zeromicro/go-zero/core/stores/redis"
)

func newGuardedAuth(t *testing.T, repo IUserRepo, mfa MfaProvider) (*AuthService, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.MustNewRedis(redis.RedisConf{Host: mr.Addr(), Type: redis.NodeType})
	return NewAuthService(repo, fakeTokens{}, mfa, "secret", rdb), mr
}

// 每秒 100 次的 IP 限流挡不住换 IP 慢慢试：同一个账号连续输错太多次，要先锁一段时间，连对的密码也不放行。
func TestLoginLocksAccountAfterRepeatedFailures(t *testing.T) {
	repo := &fakeRepo{user: &types.UserBaseinfo{UserID: 1, Username: "alice", Password: sha256Hex("right")}}
	auth, mr := newGuardedAuth(t, repo, nil)
	ctx := context.Background()

	for i := 0; i < maxLoginFailures; i++ {
		_, err := auth.Login(ctx, "alice", "wrong", "")
		if code := codeOf(t, err); code != xerr.InvalidParam {
			t.Fatalf("attempt %d: code %d, want InvalidParam", i+1, code)
		}
	}
	_, err := auth.Login(ctx, "alice", "right", "")
	if code := codeOf(t, err); code != 429 {
		t.Fatalf("locked account with right password: code %d, want 429", code)
	}

	mr.FastForward(loginLockWindow)
	if _, err := auth.Login(ctx, "alice", "right", ""); err != nil {
		t.Fatalf("login after the lock window: %v", err)
	}
}

// 登录成功清零：偶尔输错几次的正常用户不会被累计锁住。
func TestLoginSuccessResetsFailures(t *testing.T) {
	repo := &fakeRepo{user: &types.UserBaseinfo{UserID: 1, Username: "alice", Password: sha256Hex("right")}}
	auth, _ := newGuardedAuth(t, repo, nil)
	ctx := context.Background()

	for round := 0; round < 3; round++ {
		for i := 0; i < maxLoginFailures-1; i++ {
			_, _ = auth.Login(ctx, "alice", "wrong", "")
		}
		if _, err := auth.Login(ctx, "alice", "right", ""); err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
	}
}

type mfaRepo struct{ *fakeRepo }

func (mfaRepo) CheckExistsMFA(context.Context, int64) (bool, error)        { return true, nil }
func (mfaRepo) FindUserMFASecret(context.Context, int64) (string, error) { return "SECRET", nil }

type acceptCode string

func (a acceptCode) ValidateMfaCode(_ context.Context, _, code string) error {
	if code != string(a) {
		return errors.New("bad code")
	}
	return nil
}

// TOTP 码 30 秒内都有效：被人从屏幕上看到或者中间人截到，同一个码不能拿来再登一次。
func TestMfaCodeCannotBeReused(t *testing.T) {
	repo := mfaRepo{&fakeRepo{user: &types.UserBaseinfo{UserID: 1, Username: "alice", Password: sha256Hex("right")}}}
	auth, _ := newGuardedAuth(t, repo, acceptCode("123456"))
	ctx := context.Background()

	if _, err := auth.Login(ctx, "alice", "right", "123456"); err != nil {
		t.Fatalf("first use: %v", err)
	}
	if _, err := auth.Login(ctx, "alice", "right", "123456"); err == nil {
		t.Fatal("the same TOTP code was accepted twice")
	}
}
