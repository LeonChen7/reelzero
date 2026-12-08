package xerr

import (
	"context"
	"errors"

	"github.com/zeromicro/go-zero/core/logx"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// maxStandardGRPCCode 是 gRPC 标准状态码的最大值（codes.Unauthenticated = 16）。
// 大于它的状态码都是我们自己塞进去的业务码。
const maxStandardGRPCCode = codes.Unauthenticated

// GRPCStatus 让 CodeError 穿过 gRPC 时保留业务码。
//
// grpc-go 在服务端把 handler 返回的 error 转成状态码时，会先看它（或它包着的错误）
// 有没有实现 GRPCStatus()。修复前 CodeError 没实现，于是一律变成 codes.Unknown，
// 网关拿到后认不出来，全部变成 1001「系统繁忙」。
//
//   - 系统错误（ServerBusy）映射成 codes.Internal：go-zero 的熔断器会把它算作失败；
//   - 业务错误（参数错误、未授权等）直接用业务码当状态码：熔断器视为“正常”，不会误熔断。
//
// Msg 原样传过去，内部的 err（可能含 SQL 等细节）不会跨服务泄露。
func (e *CodeError) GRPCStatus() *status.Status {
	if e.Code == ServerBusy {
		return status.New(codes.Internal, e.Msg)
	}
	return status.New(codes.Code(e.Code), e.Msg)
}

// FromRPCError 网关侧：把 RPC 返回的 gRPC 状态错误还原成 CodeError。
// 只认业务码（> 16）；超时、不可用、Internal 等标准状态码返回 false，交给调用方按系统错误处理。
func FromRPCError(err error) (*CodeError, bool) {
	if err == nil {
		return nil, false
	}
	st, ok := status.FromError(err)
	if !ok || st.Code() <= maxStandardGRPCCode {
		return nil, false
	}
	return &CodeError{Code: int(st.Code()), Msg: st.Message(), err: err}, true
}

// UnaryServerInterceptor 注册在每个 RPC 服务上：把错误链里的 CodeError 提到最外层再交给 gRPC。
//
// 如果 logic 返回的是被 pkgerrors.WithMessage 包过一层的 CodeError，grpc-go 虽然能找到 GRPCStatus()，
// 但会把 message 换成外层的 err.Error()（带上内部细节）。这里统一处理，保证调用方拿到的 msg 是干净的；
// 系统错误的完整错误链在这里记一条日志（带 trace_id），否则跨服务之后就再也看不到了。
func UnaryServerInterceptor(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	resp, err := handler(ctx, req)
	if err == nil {
		return resp, nil
	}
	var codeErr *CodeError
	if !errors.As(err, &codeErr) {
		logx.WithContext(ctx).Errorf("rpc %s failed: %+v", info.FullMethod, err)
		return resp, err
	}
	if codeErr.Code == ServerBusy {
		logx.WithContext(ctx).Errorf("rpc %s failed: %+v", info.FullMethod, err)
	}
	return resp, codeErr.GRPCStatus().Err()
}

// isCodeError 判断 err 链上是否已经有 CodeError
func isCodeError(err error) bool {
	var codeErr *CodeError
	return errors.As(err, &codeErr)
}
