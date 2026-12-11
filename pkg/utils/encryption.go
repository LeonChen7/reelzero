package myutils

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
)

// 密码哈希的存储格式：
//
//	$pbkdf2-sha256$<迭代次数>$<盐 base64>$<派生密钥 base64>
//
// 盐和迭代次数都写在哈希里：每个用户的盐不同，彩虹表失效；以后调高迭代次数，
// 老哈希照样能验证，登录成功时再按新参数重算（VerifyPassword 返回 needsRehash）。
// 不带格式前缀的 64 位 hex 是早期的无盐 SHA-256，照样能验证，登录时升级。
const (
	passwordScheme = "pbkdf2-sha256"
	// DefaultPasswordIterations 是 OWASP 对 PBKDF2-HMAC-SHA256 的建议值（2023）。
	DefaultPasswordIterations = 600_000
	passwordSaltLen           = 16
	passwordKeyLen            = 32
	maxPasswordIterations     = 10_000_000
)

// passwordIterations 只在测试里调低，生产代码不要改。
var passwordIterations = DefaultPasswordIterations

var b64 = base64.RawStdEncoding

var errMalformedHash = errors.New("malformed password hash")

// HashPassword 用随机盐做 PBKDF2-HMAC-SHA256，返回可直接存库的字符串。
func HashPassword(password string) (string, error) {
	salt := make([]byte, passwordSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, passwordIterations, passwordKeyLen)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("$%s$%d$%s$%s", passwordScheme, passwordIterations, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// VerifyPassword 校验密码是否匹配。
//
// needsRehash 为 true 表示这条哈希是旧格式（无盐 SHA-256）或迭代次数低于当前值：
// 密码已经验证通过，调用方应该用 HashPassword 重算一次并写回数据库。
// 这样老用户不用重置密码，下次登录时就悄悄升级了。
func VerifyPassword(password, encoded string) (ok, needsRehash bool) {
	if isLegacySHA256(encoded) {
		sum := sha256.Sum256([]byte(password))
		want, _ := hex.DecodeString(encoded)
		return subtle.ConstantTimeCompare(sum[:], want) == 1, true
	}
	iter, salt, want, err := parsePasswordHash(encoded)
	if err != nil {
		return false, false
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, iter, len(want))
	if err != nil {
		return false, false
	}
	// 逐字节比较遇到第一个不同就返回，耗时会泄露“前几个字节对了”；ConstantTimeCompare 总是比完全部字节。
	return subtle.ConstantTimeCompare(got, want) == 1, iter < passwordIterations
}

// BurnPasswordCheck 在用户名不存在时调用：做一次和真实校验同样耗时的计算。
// 否则“用户不存在”几乎立即返回，“密码错误”要算几百毫秒，攻击者靠响应时间就能枚举出哪些用户名存在。
func BurnPasswordCheck(password string) {
	VerifyPassword(password, dummyHash())
}

var dummyHash = sync.OnceValue(func() string {
	h, _ := HashPassword("timing-equaliser")
	return h
})

func isLegacySHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func parsePasswordHash(s string) (iter int, salt, key []byte, err error) {
	parts := strings.Split(s, "$")
	// "", scheme, iter, salt, key
	if len(parts) != 5 || parts[0] != "" || parts[1] != passwordScheme {
		return 0, nil, nil, errMalformedHash
	}
	iter, err = strconv.Atoi(parts[2])
	if err != nil || iter <= 0 || iter > maxPasswordIterations {
		return 0, nil, nil, errMalformedHash
	}
	if salt, err = b64.DecodeString(parts[3]); err != nil || len(salt) == 0 {
		return 0, nil, nil, errMalformedHash
	}
	if key, err = b64.DecodeString(parts[4]); err != nil || len(key) < 16 {
		return 0, nil, nil, errMalformedHash
	}
	return iter, salt, key, nil
}
