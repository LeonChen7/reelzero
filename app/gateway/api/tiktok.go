// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.1

package main

import (
	"context"
	"flag"
	"fmt"
	"log"

	"go_zero-tiktok/app/gateway/api/internal/config"
	"go_zero-tiktok/app/gateway/api/internal/handler"
	"go_zero-tiktok/app/gateway/api/internal/middleware/accesslog"
	token "go_zero-tiktok/app/gateway/api/internal/middleware/token"
	"go_zero-tiktok/app/gateway/api/internal/svc"
	jwtpkg "go_zero-tiktok/pkg/jwt"
	appLogger "go_zero-tiktok/pkg/logger"
	"go_zero-tiktok/pkg/xerr"

	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/rest/httpx"
)

var configFile = flag.String("f", "etc/tiktok-api.yaml", "the config file")

func main() {
	flag.Parse()

	var c config.Config
	conf.MustLoad(*configFile, &c, conf.UseEnv())
	level := "info"
	if c.Mode == "dev" || c.Mode == "test" {
		level = "debug"
	}
	appLogger.Init("gateway-api", level)
	appLogger.RegisterOTelTraceExtractor()
	defer appLogger.Close()

	jwtpkg.SetSecureCookies(c.Auth.SecureCookie) // 上了 HTTPS 就在 yaml 里打开
	// ACCESS_SECRET 没设置时这里是空字符串，空密钥签的令牌谁都能伪造：宁可起不来
	if err := jwtpkg.CheckSecret(c.Auth.AccessSecret); err != nil {
		log.Fatalf("gateway: %v", err)
	}

	// 访问日志放在最外层，鉴权拒绝的 401、限流拒绝的 429 也能记到。
	// 配置里关掉了 go-zero 自带的 LogHandler（它对 5xx 会把 Cookie 和请求体一起写进日志）。
	server := rest.MustNewServer(c.RestConf,
		func(s *rest.Server) { s.Use(accesslog.Middleware) },
		token.WithAuth(c.Auth.AccessSecret, c.Auth.PublicPaths))
	appLogger.RegisterLogxBridge()
	defer server.Stop()

	ctx := svc.NewServiceContext(c)
	defer ctx.Close()
	handler.RegisterHandlers(server, ctx)
	// 按错误类型给 HTTP 状态码（业务码照旧在 body 里）：
	// 参数错误 400、未登录 401、限流 429、系统错误 500、下游不可用 502、超时 504
	httpx.SetErrorHandlerCtx(func(ctx context.Context, err error) (int, any) {
		return xerr.Respond(ctx, err)
	})

	fmt.Printf("Starting server at %s:%d...\n", c.Host, c.Port)
	server.Start()
}
