package token

import (
	"fmt"
	"strings"
)

// MinSecretBytes HS256 的密钥至少要和哈希输出一样长：256 位，32 字节（RFC 7518 3.2）。
const MinSecretBytes = 32

// placeholders 文档、示例配置里出现过的占位值。它们是公开的，用它签名等于没签名。
var placeholders = []string{"your_access_secret", "changeme", "secret"}

// CheckSecret 启动时检查 JWT 签名密钥。
//
// 配置里是 AccessSecret: "${ACCESS_SECRET}"：环境变量没设置时它就是空字符串，
// HMAC 用空密钥照样能签、能验，任何人都能自己签一个 user_id=1 的令牌；
// 文档里的占位值也一样是公开的。服务宁可起不来，也不能带着这样的密钥上线。
func CheckSecret(secret string) error {
	s := strings.TrimSpace(secret)
	if s == "" {
		return fmt.Errorf("JWT 密钥为空：环境变量 ACCESS_SECRET 没有设置")
	}
	for _, p := range placeholders {
		if strings.EqualFold(s, p) {
			return fmt.Errorf("JWT 密钥是公开的占位值 %q：请换成随机生成的值（openssl rand -hex 32）", p)
		}
	}
	if len(s) < MinSecretBytes {
		return fmt.Errorf("JWT 密钥只有 %d 字节，至少需要 %d 字节（openssl rand -hex 32）", len(s), MinSecretBytes)
	}
	return nil
}
