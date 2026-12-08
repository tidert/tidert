package web

import (
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/platform/safehttp"
)

func blockedIP(ip net.IP) bool { return safehttp.BlockedIP(ip) }

func newGuardedClient(timeout time.Duration, allowPrivate bool, checkRedirect func(*http.Request, []*http.Request) error) *http.Client {
	return safehttp.Client(timeout, allowPrivate, checkRedirect)
}

func hostOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return u.Hostname()
}
