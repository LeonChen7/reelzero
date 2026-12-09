package token

import "testing"

// 修复前 claims 只有 user_id、token_type 和秒级时间戳：同一用户同一秒签两次，得到的是同一个字符串。
// 两台设备同一秒登录，Redis 里只有一个 refresh_token:<token> key，一台刷新就把另一台踢掉。
func TestTokensIssuedInTheSameSecondDiffer(t *testing.T) {
	a, err := GenerateRefreshToken("secret", "42")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := GenerateRefreshToken("secret", "42")
	if a == b {
		t.Fatal("two refresh tokens for the same user in the same second are identical")
	}
	ca, err := ParseToken("secret", a)
	if err != nil {
		t.Fatal(err)
	}
	if ca.ID == "" || ca.UserID != "42" || ca.TokenType != RefreshTokenType {
		t.Fatalf("unexpected claims: %+v", ca)
	}
}

func TestParseTokenRejectsWrongSecret(t *testing.T) {
	tok, _ := GenerateAccessToken("secret", "42")
	if _, err := ParseToken("other", tok); err == nil {
		t.Fatal("token signed with another secret was accepted")
	}
}
