// Package xray exposes the gateway-side signals that the X-ray mode of the web
// client visualises: rate-limit rejections, circuit-breaker rejections and
// feed fan-out. They are ordinary Prometheus metrics on the gateway's /metrics.
package xray

import (
	"context"
	"errors"
	"path"

	"github.com/zeromicro/go-zero/core/breaker"
	"github.com/zeromicro/go-zero/core/metric"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const namespace = "reelzero"

var (
	// RateLimited counts requests rejected with 429 by the per-client limiter.
	RateLimited = metric.NewCounterVec(&metric.CounterVecOpts{
		Namespace: namespace, Subsystem: "gateway", Name: "rate_limited_total",
		Help: "Requests rejected by the per-client rate limiter.",
	})

	// BreakerRejected counts RPC calls that an open circuit breaker failed fast.
	BreakerRejected = metric.NewCounterVec(&metric.CounterVecOpts{
		Namespace: namespace, Subsystem: "gateway", Name: "breaker_rejected_total",
		Help: "RPC calls rejected by an open circuit breaker.", Labels: []string{"method"},
	})

	// BreakerCalls counts every RPC call that went through a breaker, by outcome.
	BreakerCalls = metric.NewCounterVec(&metric.CounterVecOpts{
		Namespace: namespace, Subsystem: "gateway", Name: "breaker_calls_total",
		Help: "RPC calls seen by the circuit breaker, by outcome (ok, failure, rejected).", Labels: []string{"method", "outcome"},
	})

	// FeedDegraded counts feed pages served without author info or interaction stats
	// because that dependency failed or timed out. The response is still 200.
	FeedDegraded = metric.NewCounterVec(&metric.CounterVecOpts{
		Namespace: namespace, Subsystem: "gateway", Name: "feed_degraded_total",
		Help: "Feed pages served with a dependency missing, by dependency (user, interaction).", Labels: []string{"dep"},
	})

	// BackgroundDropped counts after-the-response tasks dropped because the queue was full.
	BackgroundDropped = metric.NewCounterVec(&metric.CounterVecOpts{
		Namespace: namespace, Subsystem: "gateway", Name: "background_dropped_total",
		Help: "Background tasks dropped because the queue was full, by task name.", Labels: []string{"name"},
	})

	// FanoutInboxes counts follower inboxes written by feed fan-out.
	FanoutInboxes = metric.NewCounterVec(&metric.CounterVecOpts{
		Namespace: namespace, Subsystem: "gateway", Name: "fanout_inboxes_total",
		Help: "Follower inboxes a published video was pushed into.",
	})

	// FanoutLast records the size and duration of the most recent fan-out.
	FanoutLast = metric.NewGaugeVec(&metric.GaugeVecOpts{
		Namespace: namespace, Subsystem: "gateway", Name: "fanout_last",
		Help: "Most recent fan-out: inboxes written and milliseconds taken.", Labels: []string{"field"},
	})
)

// BreakerInterceptor is go-zero's client circuit breaker with metrics attached.
// Use it with RpcClientConf.Middlewares.Breaker = false, so calls are not
// guarded twice. Breakers are keyed by target and method, as in go-zero.
func BreakerInterceptor(ctx context.Context, method string, req, reply any,
	cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
	err := breaker.DoWithAcceptableCtx(ctx, path.Join(cc.Target(), method), func() error {
		return invoker(ctx, method, req, reply, cc, opts...)
	}, Acceptable)

	switch {
	case errors.Is(err, breaker.ErrServiceUnavailable):
		BreakerRejected.Inc(method)
		BreakerCalls.Inc(method, "rejected")
	case err != nil && !Acceptable(err):
		BreakerCalls.Inc(method, "failure")
	default:
		BreakerCalls.Inc(method, "ok")
	}
	return err
}

// Acceptable mirrors go-zero's zrpc/internal/codes.Acceptable: which errors do
// not count as failures for the breaker. Business codes (> 16) are acceptable.
func Acceptable(err error) bool {
	switch status.Code(err) {
	case codes.DeadlineExceeded, codes.Internal, codes.Unavailable, codes.DataLoss,
		codes.Unimplemented, codes.ResourceExhausted:
		return false
	default:
		return true
	}
}
