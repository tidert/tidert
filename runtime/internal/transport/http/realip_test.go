package http

import (
	"net/http/httptest"
	"testing"
)

func TestForwardedClientIP_OnlyTheProxysOwnHopIsTrusted(t *testing.T) {
	cases := []struct {
		remote string
		xff    string
		extra  map[string]string
		want   string
	}{
		{"127.0.0.1:5000", "203.0.113.9", nil, "203.0.113.9"},
		{"127.0.0.1:5000", "1.2.3.4, 203.0.113.9", nil, "203.0.113.9"},
		{"127.0.0.1:5000", "", map[string]string{"X-Real-IP": "1.2.3.4", "True-Client-IP": "5.6.7.8"}, ""},
		{"198.51.100.7:4000", "1.2.3.4", nil, ""},
		{"127.0.0.1:5000", "not-an-ip", nil, ""},
		// Cloudflare in front of our proxy: its edge is the trusted hop, it names the client.
		{"127.0.0.1:5000", "162.158.10.1", map[string]string{"CF-Connecting-IP": "203.0.113.50"}, "203.0.113.50"},
		{"127.0.0.1:5000", "2606:4700::1", map[string]string{"CF-Connecting-IP": "203.0.113.51"}, "203.0.113.51"},
		// A caller reaching the server directly cannot pose as Cloudflare.
		{"127.0.0.1:5000", "198.51.100.7", map[string]string{"CF-Connecting-IP": "203.0.113.52"}, "198.51.100.7"},
		{"198.51.100.7:4000", "", map[string]string{"CF-Connecting-IP": "203.0.113.53"}, ""},
		{"127.0.0.1:5000", "162.158.10.1", map[string]string{"CF-Connecting-IP": "junk"}, "162.158.10.1"},
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		for k, v := range c.extra {
			r.Header.Set(k, v)
		}
		if got := forwardedClientIP(r); got != c.want {
			t.Fatalf("remote %s xff %q extra %v: got %q want %q", c.remote, c.xff, c.extra, got, c.want)
		}
	}
}
