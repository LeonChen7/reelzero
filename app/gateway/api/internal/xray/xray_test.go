package xray

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

func TestAcceptable(t *testing.T) {
	tests := []struct {
		err  error
		want bool
	}{
		{nil, true},
		{status.Error(codes.InvalidArgument, "bad"), true},
		{status.Error(codes.Code(1002), "business"), true},
		{errors.New("plain"), true}, // codes.Unknown
		{status.Error(codes.Internal, "db down"), false},
		{status.Error(codes.DeadlineExceeded, "slow"), false},
		{status.Error(codes.Unavailable, "gone"), false},
		{status.Error(codes.ResourceExhausted, "shed"), false},
	}
	for _, tt := range tests {
		if got := Acceptable(tt.err); got != tt.want {
			t.Errorf("Acceptable(%v) = %v, want %v", tt.err, got, tt.want)
		}
	}
}

// A backend that keeps failing must eventually be cut off by the breaker.
func TestBreakerInterceptorOpensOnFailures(t *testing.T) {
	cc, err := grpc.NewClient("passthrough:///xray-test-target", grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer cc.Close()

	failing := func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, opts ...grpc.CallOption) error {
		return status.Error(codes.Internal, "boom")
	}
	rejected := 0
	for i := 0; i < 500; i++ {
		err := BreakerInterceptor(context.Background(), "/test.Svc/Call", nil, nil, cc, failing)
		if status.Code(err) != codes.Internal {
			rejected++
		}
	}
	if rejected == 0 {
		t.Fatal("breaker never opened after 500 consecutive Internal errors")
	}
	t.Logf("breaker rejected %d of 500 calls", rejected)
}
