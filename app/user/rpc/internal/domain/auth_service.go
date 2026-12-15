package user_service

import (
	"context"
	"errors"

	myutils "go_zero-tiktok/pkg/utils"
	"go_zero-tiktok/pkg/xerr"

	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/core/stores/redis"
)

// TokenProvider token 生成与管理接口
type TokenProvider interface {
	GenerateAccessToken(secret string, userID int64) (string, error)
	GenerateRefreshToken(secret string, userID int64) (string, error)
	SaveRefreshToken(ctx context.Context, rdb *redis.Redis, refreshToken string, userID int64) error
	// ParseToken 校验签名和有效期，返回 token 里的声明。
	ParseToken(secret, tokenStr string) (*TokenClaims, error)
	// ConsumeRefreshToken 原子地取出并删除 refresh token，同一个 token 只能成功一次。
	ConsumeRefreshToken(ctx context.Context, rdb *redis.Redis, refreshToken string) (int64, error)
}

// TokenClaims 是 domain 关心的 token 声明。
type TokenClaims struct {
	UserID    int64
	TokenType string
}

const refreshTokenType = "refresh"

// MfaProvider MFA 验证接口
type MfaProvider interface {
	ValidateMfaCode(ctx context.Context, secret, code string) error
}

type LoginResult struct {
	UserID       int64
	AccessToken  string
	RefreshToken string
}

type AuthService struct {
	userRepo IUserRepo
	token    TokenProvider
	mfa      MfaProvider
	secret   string
	rdb      *redis.Redis
}

func NewAuthService(userRepo IUserRepo, token TokenProvider, mfa MfaProvider, secret string, rdb *redis.Redis) *AuthService {
	return &AuthService{
		userRepo: userRepo,
		token:    token,
		mfa:      mfa,
		secret:   secret,
		rdb:      rdb,
	}
}

// Register 用户注册
func (s *AuthService) Register(ctx context.Context, username, password string) (int64, error) {
	// 查询已存在用户：查询成功说明用户名被占用；查询出错时需区分“用户不存在”与 DB 故障
	_, err := s.userRepo.GetUserByUsername(ctx, username)
	if err == nil {
		return 0, xerr.NewInvalidParam("用户名已存在，请更换后重试")
	}
	var codeErr *xerr.CodeError
	if !errors.As(err, &codeErr) {
		// 非业务错误（DB 故障等），直接返回，避免被误判为“用户名不存在”
		return 0, xerr.HandleDaoError(err, "Register.GetUserByUsername")
	}

	hash, err := myutils.HashPassword(password)
	if err != nil {
		return 0, xerr.HandleDaoError(err, "Register.HashPassword")
	}
	userID := myutils.GenerateUserID()
	if err := s.userRepo.CreateUserFromParams(ctx, userID, username, hash, ""); err != nil {
		return 0, xerr.HandleDaoError(err, "Register.CreateUser")
	}

	return userID, nil
}

// Login 用户登录
func (s *AuthService) Login(ctx context.Context, username, password, mfaCode string) (*LoginResult, error) {
	if err := s.checkLocked(ctx, username); err != nil {
		return nil, err
	}
	user, err := s.userRepo.GetUserByUsername(ctx, username)
	if err != nil {
		var codeErr *xerr.CodeError
		if !errors.As(err, &codeErr) {
			// 数据库故障：如实报系统错误，让熔断器和告警看得见，不要说成“用户名或密码错误”
			return nil, xerr.HandleDaoError(err, "Login.GetUserByUsername")
		}
		// 用户不存在：也做一次同样耗时的哈希，不让响应时间泄露用户名是否存在
		myutils.BurnPasswordCheck(password)
		s.recordFailure(ctx, username) // 不存在的账号也计数，否则能借锁不锁探测账号是否存在
		return nil, xerr.NewInvalidParam("用户名或密码错误")
	}

	ok, needsRehash := myutils.VerifyPassword(password, user.Password)
	if !ok {
		s.recordFailure(ctx, username)
		return nil, xerr.NewInvalidParam("用户名或密码错误")
	}
	if needsRehash {
		s.upgradePasswordHash(ctx, user.UserID, user.Password, password)
	}

	mfaOk, err := s.userRepo.CheckExistsMFA(ctx, user.UserID)
	if err != nil {
		return nil, xerr.HandleDaoError(err, "Login.CheckExistsMFA")
	}
	if mfaOk {
		if mfaCode == "" {
			return nil, xerr.NewInvalidParam("MFA 代码不能为空")
		}
		secret, err := s.userRepo.FindUserMFASecret(ctx, user.UserID)
		if err != nil {
			return nil, xerr.HandleDaoError(err, "Login.FindUserMFASecret")
		}
		if err := s.mfa.ValidateMfaCode(ctx, secret, mfaCode); err != nil {
			s.recordFailure(ctx, username)
			return nil, xerr.NewInvalidParam("MFA 验证失败")
		}
		fresh, err := s.claimMfaCode(ctx, user.UserID, mfaCode)
		if err != nil {
			return nil, xerr.HandleDaoError(err, "Login.ClaimMfaCode")
		}
		if !fresh {
			return nil, xerr.NewInvalidParam(mfaCodeUsedMsg)
		}
	}

	s.resetFailures(ctx, username)

	accessToken, err := s.token.GenerateAccessToken(s.secret, user.UserID)
	if err != nil {
		return nil, xerr.HandleDaoError(err, "Login.GenerateAccessToken")
	}

	refreshToken, err := s.token.GenerateRefreshToken(s.secret, user.UserID)
	if err != nil {
		return nil, xerr.HandleDaoError(err, "Login.GenerateRefreshToken")
	}

	if err := s.token.SaveRefreshToken(ctx, s.rdb, refreshToken, user.UserID); err != nil {
		return nil, xerr.HandleDaoError(err, "Login.SaveRefreshToken")
	}

	return &LoginResult{
		UserID:       user.UserID,
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
	}, nil
}

// upgradePasswordHash 把旧格式的哈希换成当前格式。只有这里能拿到明文密码，所以迁移只能在登录成功时做。
// 失败不影响登录，下次登录再试。
func (s *AuthService) upgradePasswordHash(ctx context.Context, userID int64, oldHash, password string) {
	newHash, err := myutils.HashPassword(password)
	if err != nil {
		logx.WithContext(ctx).Errorf("rehash password for user %d: %v", userID, err)
		return
	}
	if err := s.userRepo.UpdatePasswordHash(ctx, userID, oldHash, newHash); err != nil {
		logx.WithContext(ctx).Errorf("upgrade password hash for user %d: %v", userID, err)
	}
}

// RefreshToken 刷新令牌
func (s *AuthService) RefreshToken(ctx context.Context, oldRefreshToken string) (accessToken, refreshToken string, err error) {
	claims, err := s.token.ParseToken(s.secret, oldRefreshToken)
	if err != nil {
		return "", "", xerr.NewUnauthorized("解析刷新令牌失败")
	}
	if claims.TokenType != refreshTokenType {
		return "", "", xerr.NewUnauthorized("无效的刷新令牌")
	}

	// 先消费：取出并删除。并发拿同一个 token 刷新的请求只有一个能走到下面
	userID, err := s.token.ConsumeRefreshToken(ctx, s.rdb, oldRefreshToken)
	if err != nil {
		return "", "", xerr.NewUnauthorized("刷新令牌已失效")
	}
	if userID != claims.UserID {
		return "", "", xerr.NewUnauthorized("刷新令牌不匹配")
	}

	newAccessToken, err := s.token.GenerateAccessToken(s.secret, userID)
	if err != nil {
		return "", "", xerr.HandleDaoError(err, "RefreshToken.GenerateAccessToken")
	}

	newRefreshToken, err := s.token.GenerateRefreshToken(s.secret, userID)
	if err != nil {
		return "", "", xerr.HandleDaoError(err, "RefreshToken.GenerateRefreshToken")
	}

	if err := s.token.SaveRefreshToken(ctx, s.rdb, newRefreshToken, userID); err != nil {
		return "", "", xerr.HandleDaoError(err, "RefreshToken.SaveRefreshToken")
	}

	return newAccessToken, newRefreshToken, nil
}
