package main

import (
	"flag"
	"fmt"

	"go_zero-tiktok/app/video/rpc/internal/config"
	"go_zero-tiktok/app/video/rpc/internal/server"
	"go_zero-tiktok/app/video/rpc/internal/svc"
	"go_zero-tiktok/app/video/rpc/video_pb"
	appLogger "go_zero-tiktok/pkg/logger"
	"go_zero-tiktok/pkg/xerr"

	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/core/service"
	"github.com/zeromicro/go-zero/zrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"
)

var configFile = flag.String("f", "etc/video.yaml", "the config file")

// maxRecvMsgSize 与网关上传接口的 maxBytes 保持一致
const maxRecvMsgSize = 200 << 20

func main() {
	flag.Parse()

	var c config.Config
	conf.MustLoad(*configFile, &c, conf.UseEnv())
	level := "info"
	if c.Mode == service.DevMode || c.Mode == service.TestMode {
		level = "debug"
	}
	appLogger.Init("video-rpc", level)
	appLogger.RegisterOTelTraceExtractor()
	defer appLogger.Close()
	ctx := svc.NewServiceContext(c)
	defer ctx.Close()

	s := zrpc.MustNewServer(c.RpcServerConf, func(grpcServer *grpc.Server) {
		video_pb.RegisterVideoServiceServer(grpcServer, server.NewVideoServiceServer(ctx))

		if c.Mode == service.DevMode || c.Mode == service.TestMode {
			reflection.Register(grpcServer)
		}
	})
	// gRPC 服务端默认最多收 4MB，而 PublishVideo 会把整个视频塞进一条消息（s03 修复）。
	// 长期方案是客户端直传对象存储（s13），这里先放宽到和网关 MaxBytes 一致的 200MB。
	s.AddOptions(grpc.MaxRecvMsgSize(maxRecvMsgSize))
	// 让 CodeError 的业务码穿过 gRPC（s03 修复）
	s.AddUnaryInterceptors(xerr.UnaryServerInterceptor)
	appLogger.RegisterLogxBridge()
	defer s.Stop()

	fmt.Printf("Starting rpc server at %s...\n", c.ListenOn)
	s.Start()
}
