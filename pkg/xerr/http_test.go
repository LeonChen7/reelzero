package xerr

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	pkgerrors "github.com/pkg/errors"
	"github.com/zeromicro/go-zero/core/breaker"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// 每一类错误都要有对应的 HTTP 状态码，body 里的业务码保持不变（前端照旧按 code 判断）。
func TestRespondStatusCodes(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   int
	}{
		{"参数错误", NewInvalidParam("用户名不能为空"), 400, InvalidParam},
		{"未登录", NewUnauthorized("token invalid"), 401, Unauthorized},
		{"限流", New(429, "请求过于频繁"), 429, 429},
		{"其他业务码", New(2001, "视频不存在"), 400, 2001},
		{"系统错误", WrapServerBusy(fmt.Errorf("dial tcp: connection refused")), 500, ServerBusy},
		{"包了一层的业务错误", pkgerrors.WithMessage(NewInvalidParam("bad"), "logic"), 400, InvalidParam},
		{"RPC 透传的业务错误", overTheWire(NewInvalidParam("用户名或密码错误")), 400, InvalidParam},
		{"RPC 透传的系统错误", overTheWire(NewServerBusy()), 500, ServerBusy},
		{"下游不可用", status.Error(codes.Unavailable, "no healthy upstream"), 502, ServerBusy},
		{"下游自己在降载", status.Error(codes.ResourceExhausted, "service overloaded"), 502, ServerBusy},
		{"下游超时", status.Error(codes.DeadlineExceeded, "context deadline exceeded"), 504, ServerBusy},
		{"熔断打开", breaker.ErrServiceUnavailable, 502, ServerBusy},
		{"网关自己的超时", pkgerrors.Wrap(context.DeadlineExceeded, "call user.rpc"), 504, ServerBusy},
		{"客户端断开", status.Error(codes.Canceled, "context canceled"), StatusClientClosedRequest, ServerBusy},
		{"未知错误", fmt.Errorf("nil pointer"), 500, ServerBusy},
		// logic 里的真实写法：RPC 错误先经过 HandleDaoError 包成 ServerBusy 再返回
		{"logic 包过的下游不可用", HandleDaoError(status.Error(codes.Unavailable, "no healthy upstream"), "Feed.GetFeedVideo"), 502, ServerBusy},
		{"logic 包过的熔断", HandleDaoError(breaker.ErrServiceUnavailable, "Feed.GetFeedVideo"), 502, ServerBusy},
		{"logic 包过的下游超时", HandleDaoError(status.Error(codes.DeadlineExceeded, "context deadline exceeded"), "Feed.GetFeedVideo"), 504, ServerBusy},
		{"logic 包过的客户端断开", HandleDaoError(context.Canceled, "Feed.GetFeedVideo"), StatusClientClosedRequest, ServerBusy},
		{"logic 包过的下游内部错误", HandleDaoError(overTheWire(NewServerBusy()), "Feed.GetFeedVideo"), 500, ServerBusy},
		{"logic 包过的业务错误照旧", HandleDaoError(overTheWire(NewInvalidParam("重复点赞")), "Like"), 400, InvalidParam},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, resp := Respond(context.Background(), c.err)
			if got != c.wantStatus || resp.Code != c.wantCode {
				t.Fatalf("Respond() = %d %+v, want %d code=%d", got, resp, c.wantStatus, c.wantCode)
			}
		})
	}
}

// 系统错误的内部细节（SQL、地址）不能出现在响应体里。
func TestRespondHidesInternalMessage(t *testing.T) {
	err := &CodeError{Code: ServerBusy, Msg: "Error 1146: Table 'gozero-tiktok.user' doesn't exist"}
	code, resp := Respond(context.Background(), err)
	if code != http.StatusInternalServerError || resp.Msg != "系统繁忙" {
		t.Fatalf("Respond() = %d %+v", code, resp)
	}
}
