package main

import (
	"flag"
	"fmt"

	"go_zero-tiktok/app/communication/rpc/communication_pb"
	"go_zero-tiktok/app/communication/rpc/internal/config"
	"go_zero-tiktok/app/communication/rpc/internal/server"
	"go_zero-tiktok/app/communication/rpc/internal/svc"
	appLogger "go_zero-tiktok/pkg/logger"
	"go_zero-tiktok/pkg/xerr"

	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/core/service"
	"github.com/zeromicro/go-zero/zrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"
)

var configFile = flag.String("f", "etc/communication.yaml", "the config file")

func main() {
	flag.Parse()

	var c config.Config
	conf.MustLoad(*configFile, &c, conf.UseEnv())
	level := "info"
	if c.Mode == service.DevMode || c.Mode == service.TestMode {
		level = "debug"
	}
	appLogger.Init("communication-rpc", level)
	appLogger.RegisterOTelTraceExtractor()
	defer appLogger.Close()
	ctx := svc.NewServiceContext(c)

	s := zrpc.MustNewServer(c.RpcServerConf, func(grpcServer *grpc.Server) {
		communication_pb.RegisterCommunicationServiceServer(grpcServer, server.NewCommunicationServiceServer(ctx))

		if c.Mode == service.DevMode || c.Mode == service.TestMode {
			reflection.Register(grpcServer)
		}
	})
	// 让 CodeError 的业务码穿过 gRPC（s03 修复）
	s.AddUnaryInterceptors(xerr.UnaryServerInterceptor)
	appLogger.RegisterLogxBridge()
	defer s.Stop()

	fmt.Printf("Starting rpc server at %s...\n", c.ListenOn)
	s.Start()
}
