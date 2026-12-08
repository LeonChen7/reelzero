package middleware

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/zeromicro/go-zero/core/stores/redis/redistest"
)

// fire 用指定 RemoteAddr / 请求头打一次中间件，返回状态码
func fire(h http.HandlerFunc, remoteAddr, realIP string) int {
	req := httptest.NewRequest("GET", "/feed-items", nil)
	req.RemoteAddr = remoteAddr
	if realIP != "" {
		req.Header.Set("X-Real-IP", realIP)
	}
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec.Code
}

func okHandler(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }

func countOK(h http.HandlerFunc, n int, addr func(i int) (string, string)) int {
	ok := 0
	for i := 0; i < n; i++ {
		remote, realIP := addr(i)
		if fire(h, remote, realIP) == http.StatusOK {
			ok++
		}
	}
	return ok
}

// 原版的根因：每个新连接（新端口）都是一个新 key。修复后同一 IP 换端口也共享额度。
func TestRateLimitSameIPDifferentPortsShareQuota(t *testing.T) {
	m := NewRateLimitMiddleware(RateLimitOptions{Quota: 10, PeriodSeconds: 60})
	h := m.Handle(okHandler)
	got := countOK(h, 50, func(i int) (string, string) { return fmt.Sprintf("6.6.6.6:%d", 40000+i), "" })
	if got != 10 {
		t.Fatalf("allowed %d requests, want 10", got)
	}
}

// 放在 Nginx 后面：所有请求的对端都是 127.0.0.1，必须按 X-Real-IP 区分用户。
func TestRateLimitBehindTrustedProxy(t *testing.T) {
	resolver, err := NewIPResolver([]string{"127.0.0.1/32"})
	if err != nil {
		t.Fatal(err)
	}
	m := NewRateLimitMiddleware(RateLimitOptions{Quota: 5, PeriodSeconds: 60, Resolver: resolver})
	h := m.Handle(okHandler)

	attacker := countOK(h, 100, func(i int) (string, string) { return fmt.Sprintf("127.0.0.1:%d", 30000+i), "6.6.6.6" })
	if attacker != 5 {
		t.Fatalf("attacker allowed %d, want 5", attacker)
	}
	// 攻击者打满额度不应该影响其他用户
	for u := 0; u < 20; u++ {
		if code := fire(h, fmt.Sprintf("127.0.0.1:%d", 31000+u), fmt.Sprintf("10.0.0.%d", u+2)); code != http.StatusOK {
			t.Fatalf("normal user %d got %d", u, code)
		}
	}
}

func TestRateLimitRejectsWith429AndRetryAfter(t *testing.T) {
	m := NewRateLimitMiddleware(RateLimitOptions{Quota: 1, PeriodSeconds: 7})
	h := m.Handle(okHandler)
	fire(h, "1.1.1.1:1", "")
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "1.1.1.1:2"
	rec := httptest.NewRecorder()
	h(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status %d, want 429", rec.Code)
	}
	if rec.Header().Get("Retry-After") != "7" {
		t.Fatalf("Retry-After %q, want 7", rec.Header().Get("Retry-After"))
	}
}

func TestLocalWindowResets(t *testing.T) {
	now := time.Unix(1000, 0)
	w := newLocalWindow(time.Second, 2)
	w.now = func() time.Time { return now }
	if !w.allow("a") || !w.allow("a") || w.allow("a") {
		t.Fatal("first window should allow exactly 2")
	}
	now = now.Add(time.Second)
	if !w.allow("a") {
		t.Fatal("new window should allow again")
	}
}

// 两个网关副本共享同一个 Redis：总额度不随副本数翻倍。
func TestRateLimitSharedAcrossReplicasWithRedis(t *testing.T) {
	store := redistest.CreateRedis(t)
	gw1 := NewRateLimitMiddleware(RateLimitOptions{Quota: 10, PeriodSeconds: 60, Store: store}).Handle(okHandler)
	gw2 := NewRateLimitMiddleware(RateLimitOptions{Quota: 10, PeriodSeconds: 60, Store: store}).Handle(okHandler)

	ok := 0
	for i := 0; i < 40; i++ {
		h := gw1
		if i%2 == 1 {
			h = gw2
		}
		if fire(h, fmt.Sprintf("6.6.6.6:%d", 40000+i), "") == http.StatusOK {
			ok++
		}
	}
	if ok != 10 {
		t.Fatalf("allowed %d across 2 replicas, want 10", ok)
	}
}
