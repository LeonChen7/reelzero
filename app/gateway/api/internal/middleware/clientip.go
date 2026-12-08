package middleware

import (
	"fmt"
	"net"
	"net/http"
	"strings"
)

// IPResolver 从请求中解析真实客户端 IP。
//
// 规则：只有当 TCP 对端（r.RemoteAddr）落在受信任代理网段内（例如本机 Nginx）时，
// 才读取 X-Real-IP / X-Forwarded-For；否则一律使用 TCP 对端 IP。
// 这样客户端直连网关时伪造 X-Forwarded-For 也无法绕过按 IP 的限流。
type IPResolver struct {
	trusted []*net.IPNet
}

// NewIPResolver 用 CIDR 列表构造解析器；单个 IP（如 "127.0.0.1"）按 /32 或 /128 处理。
func NewIPResolver(trustedProxies []string) (*IPResolver, error) {
	r := &IPResolver{}
	for _, raw := range trustedProxies {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if !strings.Contains(raw, "/") {
			if ip := net.ParseIP(raw); ip != nil && ip.To4() != nil {
				raw += "/32"
			} else {
				raw += "/128"
			}
		}
		_, ipNet, err := net.ParseCIDR(raw)
		if err != nil {
			return nil, fmt.Errorf("invalid trusted proxy %q: %w", raw, err)
		}
		r.trusted = append(r.trusted, ipNet)
	}
	return r, nil
}

// ClientIP 返回请求的真实客户端 IP（不含端口）。
func (r *IPResolver) ClientIP(req *http.Request) string {
	peer := hostOnly(req.RemoteAddr)
	if !r.isTrusted(peer) {
		return peer
	}

	// 对端是受信任代理：优先 X-Real-IP（仓库自带的 Nginx 配置会设置它）
	if ip := net.ParseIP(strings.TrimSpace(req.Header.Get("X-Real-IP"))); ip != nil {
		return ip.String()
	}

	// 其次从右往左扫 X-Forwarded-For，跳过受信任代理，第一个不受信任的就是客户端。
	// 不能直接取最左边：最左边的值客户端可以随便伪造。
	if xff := req.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		for i := len(parts) - 1; i >= 0; i-- {
			ip := net.ParseIP(strings.TrimSpace(parts[i]))
			if ip == nil {
				break
			}
			if !r.isTrusted(ip.String()) {
				return ip.String()
			}
		}
	}
	return peer
}

func (r *IPResolver) isTrusted(ipStr string) bool {
	ip := net.ParseIP(ipStr)
	if ip == nil {
		return false
	}
	for _, n := range r.trusted {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// hostOnly 去掉 "ip:port" 里的端口；原版限流的根因就是把带端口的 RemoteAddr 当成了 key。
func hostOnly(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return remoteAddr
	}
	return host
}
