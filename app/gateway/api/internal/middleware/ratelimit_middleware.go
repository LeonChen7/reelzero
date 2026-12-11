package middleware

import (
	"context"
	"net/http"
	"strconv"
	"sync"
	"time"

	"go_zero-tiktok/app/gateway/api/internal/xray"
	appLogger "go_zero-tiktok/pkg/logger"
	"go_zero-tiktok/pkg/xerr"

	"github.com/zeromicro/go-zero/core/limit"
	"github.com/zeromicro/go-zero/core/stores/redis"
	"github.com/zeromicro/go-zero/rest/httpx"
)

const (
	// TooManyRequests 业务错误码，与 HTTP 429 对齐
	TooManyRequests = 429

	defaultRateLimitQuota  = 100
	defaultRateLimitPeriod = 1 // 秒
	rateLimitKeyPrefix     = "gateway:ratelimit"
)

// RateLimitOptions 限流配置。
type RateLimitOptions struct {
	// Quota 每个客户端 IP 在一个周期内允许的请求数
	Quota int
	// PeriodSeconds 周期长度（秒）
	PeriodSeconds int
	// Resolver 解析真实客户端 IP；为 nil 时只信任 TCP 对端地址
	Resolver *IPResolver
	// Store 非 nil 时用 Redis 计数（多副本共享额度）；为 nil 或 Redis 故障时退化为进程内计数
	Store *redis.Redis
}

// RateLimitMiddleware 按真实客户端 IP 限流。
//
//  1. key 是 IP，不带端口：带端口等于按 TCP 连接限流，换个连接就绕过去了；
//  2. 放在 Nginx 后面时 RemoteAddr 是 Nginx，真实 IP 由 IPResolver 从受信任代理的请求头里取；
//  3. 配了 Store 时用 Redis 计数，多个网关副本共享额度，否则 N 个副本的实际额度是 N 倍。
type RateLimitMiddleware struct {
	quota    int
	period   int
	resolver *IPResolver
	remote   *limit.PeriodLimit
	local    *localWindow
}

func NewRateLimitMiddleware(opts RateLimitOptions) *RateLimitMiddleware {
	if opts.Quota <= 0 {
		opts.Quota = defaultRateLimitQuota
	}
	if opts.PeriodSeconds <= 0 {
		opts.PeriodSeconds = defaultRateLimitPeriod
	}
	if opts.Resolver == nil {
		opts.Resolver = &IPResolver{}
	}
	m := &RateLimitMiddleware{
		quota:    opts.Quota,
		period:   opts.PeriodSeconds,
		resolver: opts.Resolver,
		local:    newLocalWindow(time.Duration(opts.PeriodSeconds)*time.Second, opts.Quota),
	}
	if opts.Store != nil {
		m.remote = limit.NewPeriodLimit(opts.PeriodSeconds, opts.Quota, opts.Store, rateLimitKeyPrefix)
	}
	return m
}

func (m *RateLimitMiddleware) Handle(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ip := m.resolver.ClientIP(r)
		if !m.allow(r.Context(), ip) {
			xray.RateLimited.Inc()
			w.Header().Set("Retry-After", strconv.Itoa(m.period))
			httpx.WriteJsonCtx(r.Context(), w, http.StatusTooManyRequests,
				xerr.HandleError(xerr.New(TooManyRequests, "请求过于频繁，请稍后再试")))
			return
		}
		next(w, r)
	}
}

func (m *RateLimitMiddleware) allow(ctx context.Context, ip string) bool {
	if m.remote != nil {
		code, err := m.remote.TakeCtx(ctx, ip)
		if err == nil {
			return code == limit.Allowed || code == limit.HitQuota
		}
		// Redis 故障时不直接放行所有请求，也不直接拒绝所有请求：退化成单机计数
		appLogger.Warnf("ratelimit: redis unavailable, fallback to local window: %v", err)
	}
	return m.local.allow(ip)
}

// localWindow 进程内固定窗口计数，按 IP 分桶。
type localWindow struct {
	mu     sync.Mutex
	window time.Duration
	quota  int
	start  time.Time
	counts map[string]int
	now    func() time.Time // 便于测试注入时钟
}

func newLocalWindow(window time.Duration, quota int) *localWindow {
	return &localWindow{window: window, quota: quota, counts: make(map[string]int), now: time.Now}
}

func (l *localWindow) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if l.start.IsZero() || now.Sub(l.start) >= l.window {
		l.start = now
		clear(l.counts)
	}
	l.counts[key]++
	return l.counts[key] <= l.quota
}
