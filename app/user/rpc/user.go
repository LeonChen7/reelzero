package main

import (
	"flag"
	"fmt"
	"log"

	"go_zero-tiktok/app/user/rpc/internal/config"
	"go_zero-tiktok/app/user/rpc/internal/server"
	"go_zero-tiktok/app/user/rpc/internal/svc"
	"go_zero-tiktok/app/user/rpc/secretmethods"
	"go_zero-tiktok/app/user/rpc/user_pb"
	jwtpkg "go_zero-tiktok/pkg/jwt"
	appLogger "go_zero-tiktok/pkg/logger"
	"go_zero-tiktok/pkg/xerr"

	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/core/service"
	"github.com/zeromicro/go-zero/zrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"
)

var configFile = flag.String("f", "etc/user.yaml", "the config file")

func main() {
	flag.Parse()

	var c config.Config
	conf.MustLoad(*configFile, &c, conf.UseEnv())
	level := "info"
	if c.Mode == service.DevMode || c.Mode == service.TestMode {
		level = "debug"
	}
	appLogger.Init("user-rpc", level)
	// user.rpc 用这个密钥签发令牌：空的或者是占位值，就等于谁都能签
	if err := jwtpkg.CheckSecret(c.JwtAuth.AccessSecret); err != nil {
		log.Fatalf("user-rpc: %v", err)
	}
	appLogger.RegisterOTelTraceExtractor()
	defer appLogger.Close()
	ctx := svc.NewServiceContext(c)

	// go-zero 默认把每个 RPC 请求的内容记进日志，登录、注册的密码，刷新令牌、MFA 密钥都在里面
	c.RpcServerConf.Middlewares.StatConf.IgnoreContentMethods = append(
		c.RpcServerConf.Middlewares.StatConf.IgnoreContentMethods, secretmethods.Methods...)

	s := zrpc.MustNewServer(c.RpcServerConf, func(grpcServer *grpc.Server) {
		user_pb.RegisterUserServiceServer(grpcServer, server.NewUserServiceServer(ctx))

		if c.Mode == service.DevMode || c.Mode == service.TestMode {
			reflection.Register(grpcServer)
		}
	})
	// 让 CodeError 的业务码穿过 gRPC
	s.AddUnaryInterceptors(xerr.UnaryServerInterceptor)
	appLogger.RegisterLogxBridge()
	defer s.Stop()

	fmt.Printf("Starting rpc server at %s...\n", c.ListenOn)
	s.Start()
}
