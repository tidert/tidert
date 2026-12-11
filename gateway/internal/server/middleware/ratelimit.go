package middleware

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/tidert/tidert/gateway/internal/auth"
	"github.com/tidert/tidert/gateway/internal/ratelimit"
)

func RateLimit(rl *ratelimit.Limiter) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if rl == nil {
				next.ServeHTTP(w, r)
				return
			}
			p, ok := auth.FromContext(r.Context())
			if !ok || p.UserID == "" {
				next.ServeHTTP(w, r)
				return
			}
			if p.IsAdmin() {
				// Surface headers even for admins so clients always know
				// the limiter exists. Admins themselves are uncapped so
				// remaining == limit at all times.
				limit, _, _ := rl.Snapshot("__limit_probe__")
				w.Header().Set("X-RateLimit-Limit", strconv.Itoa(limit))
				w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(limit))
				w.Header().Set("X-RateLimit-Reset", "0")
				next.ServeHTTP(w, r)
				return
			}
			if !rl.Allow(p.UserID) {
				// Compute a real Retry-After: the bucket's deficit divided by
				// the refill rate gives the seconds until allow() will accept
				// again. Floor at 1 so clients don't tight-loop on 0s.
				_, _, resetSec := rl.Snapshot(p.UserID)
				if resetSec < 1 {
					resetSec = 1
				}
				retry := strconv.Itoa(resetSec)
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Retry-After", retry)
				w.Header().Set("X-RateLimit-Limit", strconv.Itoa(rateLimitLimit(rl)))
				w.Header().Set("X-RateLimit-Remaining", "0")
				w.Header().Set("X-RateLimit-Reset", retry)
				w.WriteHeader(http.StatusTooManyRequests)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"detail": map[string]any{
						"code":                "rate_limit_exceeded",
						"retry_after_seconds": resetSec,
					},
				})
				return
			}
			// Surface remaining capacity on every allowed request so clients
			// can self-throttle before the next 429.
			limit, remaining, resetSec := rl.Snapshot(p.UserID)
			w.Header().Set("X-RateLimit-Limit", strconv.Itoa(limit))
			w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(remaining))
			w.Header().Set("X-RateLimit-Reset", strconv.Itoa(resetSec))
			next.ServeHTTP(w, r)
		})
	}
}

// rateLimitLimit returns the configured burst. Exposed via a small
// helper to keep the Snapshot interface symmetric (limit + remaining +
// reset) without giving the middleware direct access to private
// limiter fields.
func rateLimitLimit(rl *ratelimit.Limiter) int {
	l, _, _ := rl.Snapshot("__limit_probe__")
	return l
}
