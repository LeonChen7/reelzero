// Package accesslog 网关的访问日志，替代 go-zero 自带的 LogHandler。
//
// go-zero 的 LogHandler 对 5xx 的请求会把整个请求 dump 进错误日志，包括所有请求头
// （Cookie 里的 access_token、refresh_token）和最多 1KB 的请求体（登录表单里的密码）。
// 这里只记方法、路径（不含查询串）、状态码、耗时，trace_id 由 logx.WithContext 带上。
// 配置里要同时关掉 go-zero 的：Middlewares.Log: false。
package accesslog

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/zeromicro/go-zero/core/logx"
)

// Logf 输出一行访问日志；status >= 500 时应记为错误级别。
type Logf func(ctx context.Context, status int, line string)

// Middleware 用 logx 输出的访问日志中间件。
func Middleware(next http.HandlerFunc) http.HandlerFunc {
	return New(logxLogf)(next)
}

func logxLogf(ctx context.Context, status int, line string) {
	if status >= http.StatusInternalServerError {
		logx.WithContext(ctx).Errorf("%s", line)
		return
	}
	logx.WithContext(ctx).Infof("%s", line)
}

// New 用指定的输出函数创建中间件（测试用）。
func New(logf Logf) func(http.HandlerFunc) http.HandlerFunc {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rec := &recorder{ResponseWriter: w, status: http.StatusOK}
			next(rec, r)
			// 用 URL.Path 而不是 RequestURI：查询串里可能有 token 之类的东西
			logf(r.Context(), rec.status, fmt.Sprintf("[HTTP] %d - %s %s - %s",
				rec.status, r.Method, r.URL.Path, time.Since(start).Round(time.Microsecond)))
		}
	}
}

// recorder 记下状态码。没调用 WriteHeader 就直接 Write 的，状态码是 200。
type recorder struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (r *recorder) WriteHeader(code int) {
	if !r.wroteHeader {
		r.status, r.wroteHeader = code, true
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *recorder) Write(b []byte) (int, error) {
	r.wroteHeader = true
	return r.ResponseWriter.Write(b)
}

// Flush 透传，流式响应才不会被这一层挡住。
func (r *recorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap 让 http.ResponseController 能找到底下的 ResponseWriter。
func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }
