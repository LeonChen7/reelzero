package config

import (
	"go_zero-tiktok/pkg/dbx"

	"github.com/zeromicro/go-zero/zrpc"
)

type Config struct {
	zrpc.RpcServerConf
	DataSource string `json:"DataSource"`
	// DBPool 数据库连接池，可省略（s04 修复）
	DBPool  dbx.PoolConf `json:",optional"`
	UserRpc zrpc.RpcClientConf
}
