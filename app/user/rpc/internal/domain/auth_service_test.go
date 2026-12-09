package user_service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	types "go_zero-tiktok/pkg/contract"
	"go_zero-tiktok/pkg/xerr"

	"github.com/zeromicro/go-zero/core/stores/redis"
)

// fakeRepo 只实现登录用到的部分，其余方法不会被调用。
type fakeRepo struct {
	IUserRepo // 未实现的方法被调用时会 panic，正好暴露测试没覆盖到的路径
	user      *types.UserBaseinfo
	lookupErr error
	upgraded  []string
}

func (f *fakeRepo) GetUserByUsername(_ context.Context, username string) (*types.UserBaseinfo, error) {
	if f.lookupErr != nil {
		return nil, f.lookupErr
	}
	if f.user == nil || f.user.Username != username {
		return nil, xerr.NewInvalidParam("用户不存在")
	}
	u := *f.user
	return &u, nil
}

func (f *fakeRepo) CheckExistsMFA(context.Context, int64) (bool, error) { return false, nil }

func (f *fakeRepo) UpdatePasswordHash(_ context.Context, _ int64, oldHash, newHash string) error {
	if f.user.Password != oldHash {
		return nil
	}
	f.user.Password = newHash
	f.upgraded = append(f.upgraded, newHash)
	return nil
}

type fakeTokens struct{ TokenProvider }

func (fakeTokens) GenerateAccessToken(string, int64) (string, error)                   { return "access", nil }
func (fakeTokens) GenerateRefreshToken(string, int64) (string, error)                  { return "refresh", nil }
func (fakeTokens) SaveRefreshToken(context.Context, *redis.Redis, string, int64) error { return nil }

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func codeOf(t *testing.T, err error) int {
	t.Helper()
	var ce *xerr.CodeError
	if !errors.As(err, &ce) {
		t.Fatalf("expected xerr.CodeError, got %T: %v", err, err)
	}
	return ce.Code
}

func TestLoginDatabaseFailureIsNotReportedAsWrongPassword(t *testing.T) {
	repo := &fakeRepo{lookupErr: errors.New("dial tcp 127.0.0.1:3306: connect: connection refused")}
	auth := NewAuthService(repo, fakeTokens{}, nil, "secret", nil)

	_, err := auth.Login(context.Background(), "alice", "pw", "")
	if code := codeOf(t, err); code != xerr.ServerBusy {
		t.Fatalf("DB failure returned code %d, want ServerBusy %d", code, xerr.ServerBusy)
	}
}

func TestLoginUnknownUserAndWrongPasswordLookTheSame(t *testing.T) {
	repo := &fakeRepo{user: &types.UserBaseinfo{UserID: 1, Username: "alice", Password: sha256Hex("right")}}
	auth := NewAuthService(repo, fakeTokens{}, nil, "secret", nil)

	_, errUnknown := auth.Login(context.Background(), "bob", "whatever", "")
	_, errWrong := auth.Login(context.Background(), "alice", "wrong", "")
	if errUnknown == nil || errWrong == nil || errUnknown.Error() != errWrong.Error() {
		t.Fatalf("unknown user %v vs wrong password %v: should be indistinguishable", errUnknown, errWrong)
	}
}

func TestLoginUpgradesLegacyHashOnce(t *testing.T) {
	repo := &fakeRepo{user: &types.UserBaseinfo{UserID: 1, Username: "alice", Password: sha256Hex("hunter2")}}
	auth := NewAuthService(repo, fakeTokens{}, nil, "secret", nil)
	ctx := context.Background()

	if _, err := auth.Login(ctx, "alice", "hunter2", ""); err != nil {
		t.Fatalf("login with legacy hash: %v", err)
	}
	if len(repo.upgraded) != 1 || !strings.HasPrefix(repo.user.Password, "$pbkdf2-sha256$") {
		t.Fatalf("legacy hash was not upgraded: %q", repo.user.Password)
	}
	// 第二次登录走新哈希，不再升级
	if _, err := auth.Login(ctx, "alice", "hunter2", ""); err != nil {
		t.Fatalf("login after upgrade: %v", err)
	}
	if len(repo.upgraded) != 1 {
		t.Fatalf("upgraded %d times, want once", len(repo.upgraded))
	}
	// 错误密码不会触发升级
	if _, err := auth.Login(ctx, "alice", "nope", ""); err == nil {
		t.Fatal("wrong password accepted after upgrade")
	}
}
