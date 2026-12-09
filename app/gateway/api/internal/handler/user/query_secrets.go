package user

import (
	"net/http"

	"go_zero-tiktok/pkg/xerr"

	"github.com/zeromicro/go-zero/rest/httpx"
)

// secretParams 不允许出现在 URL 上的参数。
var secretParams = []string{"password", "mfa_code", "mfa_secret"}

// rejectSecretsInQuery 拒绝把密码、MFA 码放在 URL query 里的请求（s05 修复）。
//
// URL 会原样出现在 go-zero 的访问日志、Nginx 日志、Loki、浏览器历史和代理服务器里，
// 请求体不会。go-zero 的 form 解析两边都认，服务端不拦的话，旧客户端会一直悄悄地把密码写进日志。
// 返回 true 表示已经写了错误响应，handler 直接 return。
func rejectSecretsInQuery(w http.ResponseWriter, r *http.Request) bool {
	q := r.URL.Query()
	for _, k := range secretParams {
		if q.Has(k) {
			httpx.ErrorCtx(r.Context(), w, xerr.NewInvalidParam("密码和验证码请放在请求体里提交，不要放在 URL 上"))
			return true
		}
	}
	return false
}
