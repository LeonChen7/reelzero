package token

import (
	"crypto/rand"
	"encoding/hex"
	"time"

	"go_zero-tiktok/pkg/xerr"

	"github.com/golang-jwt/jwt/v4"
)

type Claims struct {
	UserID    string `json:"user_id"`
	TokenType string `json:"token_type"`
}

type JwtClaims struct {
	Claims
	jwt.RegisteredClaims
}

func GenerateToken(secret, userID, tokenType string, expire time.Duration) (string, error) {
	claims := JwtClaims{
		Claims: Claims{
			UserID:    userID,
			TokenType: tokenType,
		},
		RegisteredClaims: jwt.RegisteredClaims{
			// jti：每个 token 唯一（s05 修复）。修复前 claims 只有用户、类型和秒级时间戳，
			// 同一用户同一秒内签出的两个 token 一字不差，在 Redis 里是同一个 key。
			ID:        newTokenID(),
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(expire)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
			NotBefore: jwt.NewNumericDate(time.Now()),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(secret))
}

func ParseToken(secret, tokenString string) (*JwtClaims, error) {
	parsedToken, err := jwt.ParseWithClaims(tokenString, &JwtClaims{}, func(token *jwt.Token) (interface{}, error) {
		if token.Method != jwt.SigningMethodHS256 {
			return nil, xerr.New(400, unexpectedSigningMethodMessage)
		}

		return []byte(secret), nil
	})
	if err != nil {
		return nil, err
	}

	claims, ok := parsedToken.Claims.(*JwtClaims)
	if !ok || !parsedToken.Valid {
		return nil, xerr.New(400, invalidTokenMessage)
	}

	return claims, nil
}

func newTokenID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b) // Go 1.24 起 crypto/rand.Read 不会返回错误
	return hex.EncodeToString(b)
}

func GenerateAccessToken(secret, userID string) (string, error) {
	return GenerateToken(secret, userID, AccessTokenType, accessTokenExpire)
}

func GenerateRefreshToken(secret, userID string) (string, error) {
	return GenerateToken(secret, userID, RefreshTokenType, refreshTokenExpire)
}
