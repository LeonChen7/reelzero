package user_service

import (
	"context"
	"strconv"
	"time"

	"go_zero-tiktok/pkg/xerr"

	"github.com/zeromicro/go-zero/core/logx"
)

const (
	// maxLoginFailures 窗口内同一账号最多输错几次（密码或 MFA），到了就锁到窗口结束。
	maxLoginFailures = 10
	// loginLockWindow 从第一次失败开始计时，过了就清零。
	loginLockWindow = 15 * time.Minute
	// mfaCodeReuseTTL TOTP 默认前后各容忍一个 30 秒的时间步，码最长 90 秒内有效，记 90 秒就够了。
	mfaCodeReuseTTL = 90 * time.Second

	tooManyLoginFailuresMsg = "登录失败次数过多，请 15 分钟后再试"
	mfaCodeUsedMsg          = "MFA 验证码已使用，请等待下一个验证码"
)

// 按账号计数，不按 IP：网关的 IP 限流挡的是单个来源刷接口，挡不住换 IP 慢慢试一个账号。
// 代价是别人可以故意输错把你锁 15 分钟；所以只锁一个窗口、不永久锁，登录成功就清零。
func loginFailKey(username string) string { return "login:fail:" + username }

func mfaUsedKey(userID int64, code string) string {
	return "login:mfa:used:" + strconv.FormatInt(userID, 10) + ":" + code
}

// checkLocked 账号是否已经被锁。Redis 不可用时放行：限流失效比所有人都登录不了好。
func (s *AuthService) checkLocked(ctx context.Context, username string) error {
	if s.rdb == nil {
		return nil
	}
	v, err := s.rdb.GetCtx(ctx, loginFailKey(username))
	if err != nil {
		logx.WithContext(ctx).Errorf("read login failures of %q: %v", username, err)
		return nil
	}
	if n, _ := strconv.Atoi(v); n >= maxLoginFailures {
		return xerr.New(429, tooManyLoginFailuresMsg)
	}
	return nil
}

func (s *AuthService) recordFailure(ctx context.Context, username string) {
	if s.rdb == nil {
		return
	}
	key := loginFailKey(username)
	n, err := s.rdb.IncrCtx(ctx, key)
	if err != nil {
		logx.WithContext(ctx).Errorf("record login failure of %q: %v", username, err)
		return
	}
	if n == 1 {
		_ = s.rdb.ExpireCtx(ctx, key, int(loginLockWindow.Seconds()))
	}
}

func (s *AuthService) resetFailures(ctx context.Context, username string) {
	if s.rdb == nil {
		return
	}
	if _, err := s.rdb.DelCtx(ctx, loginFailKey(username)); err != nil {
		logx.WithContext(ctx).Errorf("reset login failures of %q: %v", username, err)
	}
}

// claimMfaCode 一个 TOTP 码只能成功用一次。返回 false 表示已经用过。
func (s *AuthService) claimMfaCode(ctx context.Context, userID int64, code string) (bool, error) {
	if s.rdb == nil {
		return true, nil
	}
	return s.rdb.SetnxExCtx(ctx, mfaUsedKey(userID, code), "1", int(mfaCodeReuseTTL.Seconds()))
}
