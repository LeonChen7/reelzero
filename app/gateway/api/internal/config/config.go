// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.1

package config

import (
	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/zrpc"
)

type Config struct {
	rest.RestConf
	UserRpc          zrpc.RpcClientConf
	VideoRpc         zrpc.RpcClientConf
	InteractionRpc   zrpc.RpcClientConf
	CommunicationRpc zrpc.RpcClientConf
	Auth             AuthConfig
	// Kafka 配置，用于异步发送热度分重算事件（解耦 Gateway 与 video.rpc）。
	Kafka KafkaConfig
	// RateLimit 按真实客户端 IP 限流。
	RateLimit RateLimitConfig `json:",optional"`
}

// RateLimitConfig 限流配置。
type RateLimitConfig struct {
	// Quota 每个 IP 每个周期允许的请求数
	Quota int `json:",default=100"`
	// PeriodSeconds 周期长度（秒）
	PeriodSeconds int `json:",default=1"`
	// TrustedProxies 受信任的反向代理网段；只有来自这些地址的请求才读取 X-Real-IP / X-Forwarded-For
	TrustedProxies []string `json:",optional"`
	// RedisHost 非空时用 Redis 计数，多个网关副本共享额度；为空时进程内计数
	RedisHost string `json:",optional"`
	RedisType string `json:",default=node"`
	RedisPass string `json:",optional"`
}

type AuthConfig struct {
	AccessSecret string
	AccessExpire int64
	// PublicPaths 免鉴权路径白名单，支持 * 通配（匹配任意字符，含 /）。
	// 配置为空列表时回退到 middleware/token.DefaultPublicPaths。
	PublicPaths []string `json:"PublicPaths"`
	// SecureCookie 为 true 时登录 Cookie 带 Secure 属性，浏览器只在 HTTPS 下发送。
	// 本地 http://localhost 开发保持 false，部署到 HTTPS 后打开（s05 修复）。
	SecureCookie bool `json:",default=false"`
}

// KafkaConfig Kafka 配置。
type KafkaConfig struct {
	Brokers []string `json:"Brokers"`
	Topic   string   `json:"Topic"`
	// TrackingTopic 埋点事件 topic；为空时使用默认值 tracking-events。
	TrackingTopic string `json:"TrackingTopic"`
	// FollowTopic 关注 / 取关事件 topic，video.rpc 消费后修正收件箱；为空时用默认值（s08）。
	FollowTopic string `json:",optional"`
	// Enable 是否启用 Kafka 热度分重算链路；false 时回退到同步 RPC 调用。
	Enable bool `json:"Enable"`
}
