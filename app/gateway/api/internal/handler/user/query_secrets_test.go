package user

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSecretsInQueryAreRejected(t *testing.T) {
	cases := []struct {
		name   string
		target string
		body   string
		reject bool
	}{
		{"login password in query", "/sessions?username=alice&password=123456", "", true},
		{"login mfa code in query", "/sessions?mfa_code=000000", "username=alice&password=123456", true},
		{"login in body", "/sessions", "username=alice&password=123456&mfa_code=", false},
		{"username alone in query is fine", "/sessions?username=alice", "password=123456", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, tc.target, strings.NewReader(tc.body))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			w := httptest.NewRecorder()
			if got := rejectSecretsInQuery(w, r); got != tc.reject {
				t.Fatalf("rejectSecretsInQuery = %v, want %v", got, tc.reject)
			}
			if tc.reject && !strings.Contains(w.Body.String(), "请求体") {
				t.Fatalf("missing explanation in response: %q", w.Body.String())
			}
		})
	}
}
