package user

import (
	"net/http/httptest"
	"strings"
	"testing"

	"go_zero-tiktok/app/gateway/api/internal/types"

	"github.com/zeromicro/go-zero/rest/httpx"
)

// go-zero 解析表单时会丢掉空值（httpx.GetFormValues 里 len(v) == 0 直接 continue），
// 所以 mfa_code 不标 optional 的话，没开 MFA 的用户（前端传 mfa_code=”）永远登录不上。
func TestLoginRequestMfaCodeOptional(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{name: "frontend sends empty mfa_code", body: "username=alice&password=123456&mfa_code="},
		{name: "mfa_code omitted", body: "username=alice&password=123456"},
		{name: "mfa_code provided", body: "username=alice&password=123456&mfa_code=123456"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/sessions", strings.NewReader(tc.body))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			var req types.LoginRequest
			if err := httpx.Parse(r, &req); err != nil {
				t.Fatalf("httpx.Parse() error = %v", err)
			}
			if req.Username != "alice" || req.Password != "123456" {
				t.Fatalf("unexpected parse result: %+v", req)
			}
		})
	}
}
