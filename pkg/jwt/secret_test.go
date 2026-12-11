package token

import "testing"

// 空密钥、占位值、太短的密钥都不能通过启动检查。
func TestCheckSecret(t *testing.T) {
	bad := []string{"", "   ", "your_access_secret", "YOUR_ACCESS_SECRET", "changeme", "short-but-random-7f3a"}
	for _, s := range bad {
		if CheckSecret(s) == nil {
			t.Errorf("CheckSecret(%q) passed", s)
		}
	}
	good := []string{"local-dev-only-secret-do-not-deploy", "5f2b8c1e9a7d4f3b6c0e2a8d1f9b7c5e3a1d0f8b6e4c2a0d9f7b5e3c1a8d6f4b"}
	for _, s := range good {
		if err := CheckSecret(s); err != nil {
			t.Errorf("CheckSecret(%q) = %v", s, err)
		}
	}
}

// 空密钥为什么危险：攻击者不需要知道任何东西，用空密钥自己签一个令牌，服务端用同样的空密钥验证，通过。
func TestEmptySecretLetsAnyoneForgeTokens(t *testing.T) {
	forged, err := GenerateAccessToken("", "1")
	if err != nil {
		t.Skipf("this jwt library refuses empty HMAC keys: %v", err)
	}
	claims, err := ParseToken("", forged)
	if err != nil {
		t.Skipf("this jwt library refuses empty HMAC keys: %v", err)
	}
	if claims.UserID != "1" {
		t.Fatalf("claims = %+v", claims)
	}
}
