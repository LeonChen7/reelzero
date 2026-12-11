package myutils

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

// 生产参数一次要几百毫秒，测试里调低；需要真实耗时看 BenchmarkHashPassword。
func withIterations(t *testing.T, n int) {
	t.Helper()
	old := passwordIterations
	passwordIterations = n
	t.Cleanup(func() { passwordIterations = old })
}

func legacyHash(password string) string {
	sum := sha256.Sum256([]byte(password))
	return hex.EncodeToString(sum[:])
}

func TestHashPasswordRoundTrip(t *testing.T) {
	withIterations(t, 1000)
	h, err := HashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$pbkdf2-sha256$1000$") {
		t.Fatalf("unexpected format: %s", h)
	}
	if ok, rehash := VerifyPassword("correct horse", h); !ok || rehash {
		t.Fatalf("right password: ok=%v rehash=%v, want true false", ok, rehash)
	}
	if ok, _ := VerifyPassword("correct horsE", h); ok {
		t.Fatal("wrong password accepted")
	}
}

// 无盐 SHA-256 的问题：同一个密码在所有用户那里存成同一串，一张预计算表就能反查。
func TestSamePasswordDifferentHashes(t *testing.T) {
	withIterations(t, 1000)
	a, _ := HashPassword("123456")
	b, _ := HashPassword("123456")
	if a == b {
		t.Fatal("two hashes of the same password are identical: the salt is not random")
	}
	if legacyHash("123456") != legacyHash("123456") {
		t.Fatal("unreachable")
	}
	t.Logf("旧格式（无盐 SHA-256）里 123456 永远存成 %s", legacyHash("123456"))
}

func TestLegacyHashVerifiesAndAsksForRehash(t *testing.T) {
	withIterations(t, 1000)
	old := legacyHash("hunter2")
	if ok, rehash := VerifyPassword("hunter2", old); !ok || !rehash {
		t.Fatalf("legacy hash: ok=%v rehash=%v, want true true", ok, rehash)
	}
	if ok, _ := VerifyPassword("hunter3", old); ok {
		t.Fatal("wrong password accepted against legacy hash")
	}
}

func TestWeakerIterationsAskForRehash(t *testing.T) {
	withIterations(t, 1000)
	h, _ := HashPassword("pw")
	passwordIterations = 2000 // 运维把参数调高了
	if ok, rehash := VerifyPassword("pw", h); !ok || !rehash {
		t.Fatalf("ok=%v rehash=%v, want true true", ok, rehash)
	}
}

func TestMalformedHashesAreRejected(t *testing.T) {
	for _, h := range []string{
		"",
		"plaintext",
		"$pbkdf2-sha256$abc$c2FsdA$a2V5a2V5a2V5a2V5a2V5",
		"$pbkdf2-sha256$0$c2FsdA$a2V5a2V5a2V5a2V5a2V5",
		"$pbkdf2-sha256$99999999999$c2FsdA$a2V5a2V5a2V5a2V5a2V5",
		"$bcrypt$1000$c2FsdA$a2V5a2V5a2V5a2V5a2V5",
		"$pbkdf2-sha256$1000$!!$a2V5a2V5a2V5a2V5a2V5",
		"$pbkdf2-sha256$1000$c2FsdA$c2hvcnQ", // key 太短
	} {
		if ok, _ := VerifyPassword("x", h); ok {
			t.Errorf("accepted malformed hash %q", h)
		}
	}
}

func BenchmarkHashPassword(b *testing.B) {
	for b.Loop() {
		if _, err := HashPassword("benchmark"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkLegacySHA256(b *testing.B) {
	for b.Loop() {
		_ = legacyHash("benchmark")
	}
}
