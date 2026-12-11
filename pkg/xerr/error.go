package xerr

import (
	"context"
	"errors"
	"fmt"

	pkgerrors "github.com/pkg/errors"
)

var ErrRedisError = errors.New("redis error")

const (
	ServerBusy   = 1001
	InvalidParam = 1002
	Unauthorized = 401
)

type CodeError struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	err  error
}

func (e *CodeError) Error() string {
	if e.err != nil {
		return fmt.Sprintf("Code: %d, Msg: %s, Err: %v", e.Code, e.Msg, e.err)
	}
	return fmt.Sprintf("Code: %d, Msg: %s", e.Code, e.Msg)
}

func (e *CodeError) Unwrap() error {
	return e.err
}

func (e *CodeError) Cause() error {
	return e.err
}

func New(code int, msg string) error {
	return &CodeError{Code: code, Msg: msg}
}

func NewServerBusy() error {
	return &CodeError{Code: ServerBusy, Msg: "系统繁忙"}
}

func WrapServerBusy(err error) error {
	return &CodeError{Code: ServerBusy, Msg: "系统繁忙", err: err}
}

func NewInvalidParam(msg string) error {
	return &CodeError{Code: InvalidParam, Msg: msg}
}

func NewUnauthorized(msg string) error {
	return &CodeError{Code: Unauthorized, Msg: msg}
}

func WithMessage(err error, message string) error {
	return pkgerrors.WithMessage(err, message)
}

func WithMessagef(err error, format string, args ...interface{}) error {
	return pkgerrors.WithMessagef(err, format, args...)
}

func Wrap(err error, message string) error {
	return pkgerrors.Wrap(err, message)
}

func Wrapf(err error, format string, args ...interface{}) error {
	return pkgerrors.Wrapf(err, format, args...)
}

func Cause(err error) error {
	return pkgerrors.Cause(err)
}

func HandleDaoError(err error, context string) error {
	if isCodeError(err) {
		return err
	}
	// 来自下游 RPC 的业务错误：还原业务码
	if codeErr, ok := FromRPCError(err); ok {
		return codeErr
	}
	return &CodeError{Code: ServerBusy, Msg: "系统繁忙", err: pkgerrors.WithMessage(err, context)}
}

type ApiResponse struct {
	Code int         `json:"code"`
	Msg  string      `json:"msg"`
	Data interface{} `json:"data,omitempty"`
}

func (e *CodeError) ToResponse() *ApiResponse {
	return &ApiResponse{
		Code: e.Code,
		Msg:  e.Msg,
	}
}

// HandleResponse 返回给客户端的响应体。系统错误不把内部的 Msg 透出去。
// 错误日志在 Respond 里用 logx 记（带 trace_id、进日志文件）。
func (e *CodeError) HandleResponse() *ApiResponse {
	if e.Code == ServerBusy {
		return &ApiResponse{Code: e.Code, Msg: "系统繁忙"}
	}
	return &ApiResponse{Code: e.Code, Msg: e.Msg}
}

// HandleError 只要响应体、不要状态码时用。网关的错误出口用 Respond。
func HandleError(err error) *ApiResponse {
	_, resp := Respond(context.Background(), err)
	return resp
}
