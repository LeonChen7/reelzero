package token

import (
	"net/http"
	"sync/atomic"
)

const (
	AccessTokenCookieName  = "access_token"
	RefreshTokenCookieName = "refresh_token"
)

var secureCookies atomic.Bool

// SetSecureCookies 决定 Cookie 是否带 Secure 属性（s05 修复）。网关启动时按配置 Auth.SecureCookie 调用一次。
// 带 Secure 的 Cookie 浏览器只在 HTTPS 下发送；本地用 http://localhost 开发时保持 false。
func SetSecureCookies(on bool) { secureCookies.Store(on) }

// SetAccessTokenCookie 把 access token 写入 HttpOnly Cookie。
func SetAccessTokenCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     AccessTokenCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   int(accessTokenExpire.Seconds()),
		HttpOnly: true,
		Secure:   secureCookies.Load(),
		SameSite: http.SameSiteLaxMode,
	})
}

// SetRefreshTokenCookie 把 refresh token 写入 HttpOnly Cookie。
func SetRefreshTokenCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     RefreshTokenCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   int(refreshTokenExpire.Seconds()),
		HttpOnly: true,
		Secure:   secureCookies.Load(),
		SameSite: http.SameSiteLaxMode,
	})
}

// GetAccessTokenFromCookie 从请求 Cookie 中读取 access token。
func GetAccessTokenFromCookie(r *http.Request) (string, error) {
	c, err := r.Cookie(AccessTokenCookieName)
	if err != nil {
		return "", err
	}
	return c.Value, nil
}

// GetRefreshTokenFromCookie 从请求 Cookie 中读取 refresh token。
func GetRefreshTokenFromCookie(r *http.Request) (string, error) {
	c, err := r.Cookie(RefreshTokenCookieName)
	if err != nil {
		return "", err
	}
	return c.Value, nil
}
