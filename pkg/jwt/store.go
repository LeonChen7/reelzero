package token

import (
	"context"
	"errors"

	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/core/stores/redis"
)

func refreshTokenKey(refreshToken string) string {
	return RefreshPrefix + refreshToken
}

func SaveRefreshToken(ctx context.Context, rdb *redis.Redis, refreshToken, userID string) error {
	logger := logx.WithContext(ctx)
	if err := rdb.SetexCtx(ctx, refreshTokenKey(refreshToken), userID, int(refreshTokenExpire.Seconds())); err != nil {
		logger.Errorf("save refresh token failed: %v", err)
		return err
	}

	return nil
}

// ConsumeRefreshToken 原子地取出并删除 refresh token（Redis GETDEL，需要 6.2+），返回它绑定的 userID。
//
// 修复前是 GET 之后再 DEL + SET 两步：两个请求拿着同一个旧 token 并发刷新，
// 都能在对方 DEL 之前 GET 成功，各自换到一对新 token。被盗的 refresh token
// 只要和正主同时用一次，就能长期续命。GETDEL 让同一个 token 只能被消费一次。
func ConsumeRefreshToken(ctx context.Context, rdb *redis.Redis, refreshToken string) (string, error) {
	logger := logx.WithContext(ctx)
	userID, err := rdb.GetDelCtx(ctx, refreshTokenKey(refreshToken))
	if err != nil {
		logger.Errorf("consume refresh token failed: %v", err)
		return "", err
	}
	if userID == "" {
		return "", errors.New(refreshTokenNotFoundMessage)
	}
	return userID, nil
}

func DeleteRefreshToken(ctx context.Context, rdb *redis.Redis, refreshToken string) error {
	logger := logx.WithContext(ctx)
	if _, err := rdb.DelCtx(ctx, refreshTokenKey(refreshToken)); err != nil {
		logger.Errorf("delete refresh token failed: %v", err)
		return err
	}

	return nil
}
