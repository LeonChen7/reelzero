package accesslog

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type entry struct {
	status int
	line   string
}

func capture() (Logf, *[]entry) {
	var got []entry
	return func(_ context.Context, status int, line string) { got = append(got, entry{status, line}) }, &got
}

// 5xx 的登录请求：访问日志里要有状态码和路径，不能有密码、Cookie、查询串。
func TestServerErrorDoesNotLeakSecrets(t *testing.T) {
	logf, got := capture()
	h := New(logf)(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"code":1001,"msg":"系统繁忙"}`))
	})
	req := httptest.NewRequest(http.MethodPost, "/sessions?next=/me&token=abc", strings.NewReader("username=sam&password=hunter2"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Cookie", "access_token=eyJhbGciOi.secret")
	h(httptest.NewRecorder(), req)

	if len(*got) != 1 {
		t.Fatalf("got %d lines", len(*got))
	}
	e := (*got)[0]
	if e.status != 502 || !strings.Contains(e.line, "502 - POST /sessions") {
		t.Fatalf("line = %q status=%d", e.line, e.status)
	}
	for _, secret := range []string{"hunter2", "eyJhbGciOi", "token=abc", "Cookie"} {
		if strings.Contains(e.line, secret) {
			t.Fatalf("access log leaks %q: %s", secret, e.line)
		}
	}
}

// 没有显式 WriteHeader、直接 Write 的响应记为 200；多次 WriteHeader 以第一次为准。
func TestStatusRecording(t *testing.T) {
	logf, got := capture()
	New(logf)(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) })(httptest.NewRecorder(), httptest.NewRequest("GET", "/feed-items", nil))
	New(logf)(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		w.WriteHeader(500)
	})(httptest.NewRecorder(), httptest.NewRequest("GET", "/users/me", nil))
	if (*got)[0].status != 200 || (*got)[1].status != 401 {
		t.Fatalf("got %+v", *got)
	}
}

// 流式响应要能 Flush 穿过这一层。
func TestFlushPassesThrough(t *testing.T) {
	logf, _ := capture()
	rec := httptest.NewRecorder()
	New(logf)(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("x"))
		http.NewResponseController(w).Flush()
	})(rec, httptest.NewRequest("GET", "/x", nil))
	if !rec.Flushed {
		t.Fatal("Flush did not reach the underlying writer")
	}
}
