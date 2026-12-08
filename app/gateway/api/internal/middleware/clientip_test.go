package middleware

import (
	"net/http/httptest"
	"testing"
)

func TestIPResolverClientIP(t *testing.T) {
	r, err := NewIPResolver([]string{"127.0.0.1", "10.0.0.0/8", "::1"})
	if err != nil {
		t.Fatalf("NewIPResolver: %v", err)
	}

	cases := []struct {
		name       string
		remoteAddr string
		realIP     string
		xff        string
		want       string
	}{
		{name: "direct client, port stripped", remoteAddr: "6.6.6.6:40001", want: "6.6.6.6"},
		{name: "same client different port -> same key", remoteAddr: "6.6.6.6:40999", want: "6.6.6.6"},
		{name: "untrusted peer cannot spoof X-Real-IP", remoteAddr: "6.6.6.6:1", realIP: "1.2.3.4", want: "6.6.6.6"},
		{name: "untrusted peer cannot spoof XFF", remoteAddr: "6.6.6.6:1", xff: "1.2.3.4", want: "6.6.6.6"},
		{name: "trusted nginx sets X-Real-IP", remoteAddr: "127.0.0.1:30001", realIP: "8.8.8.8", want: "8.8.8.8"},
		{name: "trusted proxy, XFF rightmost untrusted wins", remoteAddr: "127.0.0.1:30001", xff: "1.1.1.1, 9.9.9.9, 10.1.2.3", want: "9.9.9.9"},
		{name: "trusted proxy without headers falls back to peer", remoteAddr: "127.0.0.1:30001", want: "127.0.0.1"},
		{name: "garbage X-Real-IP ignored", remoteAddr: "127.0.0.1:30001", realIP: "not-an-ip", xff: "5.5.5.5", want: "5.5.5.5"},
		{name: "ipv6 loopback trusted", remoteAddr: "[::1]:5000", realIP: "2001:db8::1", want: "2001:db8::1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/feed-items", nil)
			req.RemoteAddr = tc.remoteAddr
			if tc.realIP != "" {
				req.Header.Set("X-Real-IP", tc.realIP)
			}
			if tc.xff != "" {
				req.Header.Set("X-Forwarded-For", tc.xff)
			}
			if got := r.ClientIP(req); got != tc.want {
				t.Fatalf("ClientIP() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestNewIPResolverRejectsBadCIDR(t *testing.T) {
	if _, err := NewIPResolver([]string{"10.0.0.0/99"}); err == nil {
		t.Fatal("expected error for invalid CIDR")
	}
}
