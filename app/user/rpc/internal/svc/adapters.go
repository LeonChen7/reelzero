package svc

import (
	"context"
	"io"
	"strconv"

	userdomain "go_zero-tiktok/app/user/rpc/internal/domain"
	"go_zero-tiktok/app/user/rpc/internal/domain/mfa"
	"go_zero-tiktok/pkg/jwt"
	"go_zero-tiktok/pkg/storage"

	"github.com/zeromicro/go-zero/core/stores/redis"
)

type TokenAdapter struct{}

func (a *TokenAdapter) GenerateAccessToken(secret string, userID int64) (string, error) {
	return token.GenerateAccessToken(secret, strconv.FormatInt(userID, 10))
}

func (a *TokenAdapter) GenerateRefreshToken(secret string, userID int64) (string, error) {
	return token.GenerateRefreshToken(secret, strconv.FormatInt(userID, 10))
}

func (a *TokenAdapter) SaveRefreshToken(ctx context.Context, rdb *redis.Redis, refreshToken string, userID int64) error {
	return token.SaveRefreshToken(ctx, rdb, refreshToken, strconv.FormatInt(userID, 10))
}

func (a *TokenAdapter) ParseToken(secret, tokenStr string) (*userdomain.TokenClaims, error) {
	claims, err := token.ParseToken(secret, tokenStr)
	if err != nil {
		return nil, err
	}
	userID, err := strconv.ParseInt(claims.UserID, 10, 64)
	if err != nil {
		return nil, err
	}
	return &userdomain.TokenClaims{UserID: userID, TokenType: claims.TokenType}, nil
}

func (a *TokenAdapter) ConsumeRefreshToken(ctx context.Context, rdb *redis.Redis, refreshToken string) (int64, error) {
	userID, err := token.ConsumeRefreshToken(ctx, rdb, refreshToken)
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(userID, 10, 64)
}

type MfaAdapter struct{}

func (a *MfaAdapter) ValidateMfaCode(ctx context.Context, secret, code string) error {
	return mfa.ValidateMfaCode(ctx, secret, code)
}

func (a *MfaAdapter) GenerateSecret(ctx context.Context, userID int64) (string, string, error) {
	return mfa.GenerateSecret(ctx, strconv.FormatInt(userID, 10))
}

type StorageAdapter struct{}

func (a *StorageAdapter) DeleteFile(objectKey string) error {
	return storage.DeleteFile(objectKey)
}

func (a *StorageAdapter) UploadFile(reader io.Reader, objectKey string) (string, error) {
	return storage.UploadBytes(reader, objectKey)
}
