package xerr

import (
	"context"
	"errors"
	"testing"

	pkgerrors "github.com/pkg/errors"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// 模拟一次 RPC：服务端 handler 返回 err → 经过 UnaryServerInterceptor → grpc-go 用 status.Convert 转成状态 → 客户端收到 st.Err()
func overTheWire(err error) error {
	_, out := UnaryServerInterceptor(context.Background(), nil, &grpc.UnaryServerInfo{FullMethod: "/test.Svc/Call"},
		func(context.Context, any) (any, error) { return nil, err })
	return status.Convert(out).Err()
}

func TestCodeErrorSurvivesGRPC(t *testing.T) {
	cases := []struct {
		name     string
		rpcErr   error
		wantCode int
		wantMsg  string
	}{
		{name: "invalid param", rpcErr: NewInvalidParam("用户名或密码错误"), wantCode: InvalidParam, wantMsg: "用户名或密码错误"},
		{name: "unauthorized", rpcErr: NewUnauthorized("token invalid"), wantCode: Unauthorized, wantMsg: "token invalid"},
		{name: "custom business code", rpcErr: New(2001, "视频不存在"), wantCode: 2001, wantMsg: "视频不存在"},
		{name: "wrapped business error", rpcErr: pkgerrors.WithMessage(NewInvalidParam("用户名已存在，请更换后重试"), "Register"), wantCode: InvalidParam, wantMsg: "用户名已存在，请更换后重试"},
		{name: "server busy stays server busy", rpcErr: WrapServerBusy(errors.New("dial tcp 127.0.0.1:3309: connection refused")), wantCode: ServerBusy, wantMsg: "系统繁忙"},
		{name: "plain error is server busy", rpcErr: errors.New("boom"), wantCode: ServerBusy, wantMsg: "系统繁忙"},
		{name: "deadline exceeded is server busy", rpcErr: context.DeadlineExceeded, wantCode: ServerBusy, wantMsg: "系统繁忙"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := HandleDaoError(overTheWire(tc.rpcErr), "test")
			var ce *CodeError
			if !errors.As(got, &ce) {
				t.Fatalf("HandleDaoError() = %v, want *CodeError", got)
			}
			if ce.Code != tc.wantCode || ce.Msg != tc.wantMsg {
				t.Fatalf("got (%d, %q), want (%d, %q)", ce.Code, ce.Msg, tc.wantCode, tc.wantMsg)
			}
		})
	}
}

// 系统错误必须映射成熔断器认为“失败”的状态码，业务错误不能触发熔断
func TestGRPCStatusCodeForBreaker(t *testing.T) {
	if c := status.Code(overTheWire(WrapServerBusy(errors.New("db down")))); c != codes.Internal {
		t.Fatalf("server busy → %v, want Internal", c)
	}
	if c := status.Code(overTheWire(NewInvalidParam("bad"))); c != codes.Code(InvalidParam) {
		t.Fatalf("invalid param → %v, want %d", c, InvalidParam)
	}
}

func TestHandleErrorWithRawRPCError(t *testing.T) {
	resp := HandleError(overTheWire(NewInvalidParam("用户名或密码错误")))
	if resp.Code != InvalidParam || resp.Msg != "用户名或密码错误" {
		t.Fatalf("HandleError() = %+v", resp)
	}
}

// 修复前的行为：没有拦截器、CodeError 也没实现 GRPCStatus() 时，业务码在 gRPC 边界上丢失
func TestWithoutFixBusinessCodeIsLost(t *testing.T) {
	plain := errors.New("Code: 1002, Msg: 用户名或密码错误") // 和修复前 CodeError.Error() 的输出一样
	if c := status.Code(status.Convert(plain).Err()); c != codes.Unknown {
		t.Fatalf("got %v, want Unknown", c)
	}
}
