package xerr

import (
	"context"
	"errors"
	"net/http"

	"github.com/zeromicro/go-zero/core/breaker"
	"github.com/zeromicro/go-zero/core/logx"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// StatusClientClosedRequest 客户端在响应之前断开了连接。不是标准状态码，沿用 nginx 的 499：
// 它既不是服务端的错（不该算进 5xx），也不是请求本身有问题（不该算进 4xx）。
const StatusClientClosedRequest = 499

// HTTPStatus 业务码对应的 HTTP 状态码。go-zero 的熔断、Prometheus 的 http_server_requests_code_total、
// 访问日志的级别、压测工具都只看状态码，错误不能一律返回 200。
//   - 系统错误（1001）→ 500：服务端的问题，计入错误率（下游不可用、超时再细分成 502、504，见 systemStatus）；
//   - 参数错误（1002）→ 400；
//   - 本身就是 HTTP 状态码的业务码（400、401、429、500）→ 原样；
//   - 其他业务码 → 400：请求在业务上不成立，服务端是健康的。
func HTTPStatus(code int) int {
	switch {
	case code == ServerBusy:
		return http.StatusInternalServerError
	case code == InvalidParam:
		return http.StatusBadRequest
	case code >= 400 && code < 600:
		return code
	default:
		return http.StatusBadRequest
	}
}

// Respond 网关所有错误响应的出口：决定 HTTP 状态码和响应体。
// 服务端错误（5xx）在这里记一条带 trace_id 的错误日志，客户端错误（4xx）不记，访问日志里有状态码。
func Respond(ctx context.Context, err error) (int, *ApiResponse) {
	var codeErr *CodeError
	if !errors.As(err, &codeErr) {
		// logic 里直接把 RPC 错误原样 return 的情况：业务码还原出来
		codeErr, _ = FromRPCError(err)
	}
	if codeErr != nil {
		code := HTTPStatus(codeErr.Code)
		// logic 层几乎都用 HandleDaoError 把 RPC 错误包成 ServerBusy 再返回：
		// 按里面包着的原因细分，否则下游挂了、超时、客户端断开全都是 500
		if codeErr.Code == ServerBusy && codeErr.err != nil {
			code = systemStatus(codeErr.err)
		}
		if code >= http.StatusInternalServerError {
			logx.WithContext(ctx).Errorf("request failed: code=%d msg=%s err=%+v", codeErr.Code, codeErr.Msg, err)
		}
		return code, codeErr.HandleResponse()
	}

	// 不是业务错误：下游不可用、超时、熔断、客户端断开，或者网关自己的 bug
	code := systemStatus(err)
	if code != StatusClientClosedRequest {
		logx.WithContext(ctx).Errorf("request failed: status=%d err=%+v", code, err)
	}
	return code, &ApiResponse{Code: ServerBusy, Msg: "系统繁忙"}
}

// systemStatus 把系统错误分得细一点，告警和排查时一眼能看出是哪一类：
//   - 502：下游的问题。连不上（Unavailable）、下游自己降载（ResourceExhausted）、
//     网关对它的熔断已经打开（下游最近错得太多）；
//   - 504：超时；
//   - 499：客户端走了；
//   - 500：其余，多半是网关自己的 bug。
//
// 503 不用：它留给 go-zero 网关自己的自适应降载（网关忙不过来），X-ray 的 shed 计数就是按 503 统计的，
// 两种情况混在一起，就分不清是“网关过载”还是“下游坏了”。
func systemStatus(err error) int {
	switch {
	case errors.Is(err, breaker.ErrServiceUnavailable):
		return http.StatusBadGateway
	case errors.Is(err, context.DeadlineExceeded):
		return http.StatusGatewayTimeout
	case errors.Is(err, context.Canceled):
		return StatusClientClosedRequest
	}
	switch status.Code(err) {
	case codes.Unavailable, codes.ResourceExhausted:
		return http.StatusBadGateway
	case codes.DeadlineExceeded:
		return http.StatusGatewayTimeout
	case codes.Canceled:
		return StatusClientClosedRequest
	default:
		return http.StatusInternalServerError
	}
}
