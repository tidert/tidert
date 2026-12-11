package middleware

import (
	"encoding/json"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/tidert/tidert/gateway/internal/ratelimit"
)

// RateLimitByIP throttles by client IP BEFORE the JWT verifier runs. The
// per-user limiter that ships with the auth-protected group only bites
// after a successful token check; an attacker spraying random Bearer
// tokens would otherwise hammer the JWKS lookup + verify path for free.
//
// `trustProxyHeaders` controls whether X-Forwarded-For / X-Real-IP are
// honoured. Leave it off unless the gateway is behind a reverse proxy
// you trust (Caddy, nginx, Cloudflare); otherwise clients can spoof
// their IP and bypass the limit.
func RateLimitByIP(rl *ratelimit.Limiter, trustProxyHeaders bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if rl == nil {
				next.ServeHTTP(w, r)
				return
			}
			ip := clientIP(r, trustProxyHeaders)
			if ip == "" {
				next.ServeHTTP(w, r)
				return
			}
			if !rl.Allow(ip) {
				_, _, resetSec := rl.Snapshot(ip)
				if resetSec < 1 {
					resetSec = 1
				}
				retry := strconv.Itoa(resetSec)
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Retry-After", retry)
				w.WriteHeader(http.StatusTooManyRequests)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"detail": map[string]any{
						"code":                "ip_rate_limit_exceeded",
						"retry_after_seconds": resetSec,
					},
				})
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// clientIP returns the request's client IP. With trustProxyHeaders=false
// we always use RemoteAddr (the actual TCP peer). With it enabled we
// honour the first entry of X-Forwarded-For (closest to the client),
// falling back to X-Real-IP and then RemoteAddr.
func clientIP(r *http.Request, trustProxyHeaders bool) string {
	if trustProxyHeaders {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			// First non-empty token wins. XFF can be a comma list:
			// "client, proxy1, proxy2".
			for _, part := range strings.Split(xff, ",") {
				p := strings.TrimSpace(part)
				if p != "" {
					return p
				}
			}
		}
		if xri := r.Header.Get("X-Real-IP"); xri != "" {
			return strings.TrimSpace(xri)
		}
	}
	// Strip the port off RemoteAddr (host:port).
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
