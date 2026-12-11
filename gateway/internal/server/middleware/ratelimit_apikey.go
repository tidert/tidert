package middleware

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/tidert/tidert/gateway/internal/auth"
	"github.com/tidert/tidert/gateway/internal/ratelimit"
)

// RateLimitByAPIKey throttles per individual API key (separately from
// the per-user limit). Power users with multiple keys can have a runaway
// CI key without affecting their other keys' headroom.
//
// Stack order : RateLimitByAPIKey runs AFTER RequireAuth and AFTER the
// per-user RateLimit. The strictest of the three (IP / user / key) bites
// first, and that's the desired behaviour: a flooded user is throttled
// at the user level even if individual keys are under their own caps.
//
// JWT principals are skipped — session credentials don't carry a key ID,
// so this middleware is a no-op for the dashboard / browser path.
// Skipped also when:
//   - rl is nil (limiter not configured)
//   - principal has no JTI (corrupt token? defensive)
//   - principal IsAdmin (admin overrides all)
func RateLimitByAPIKey(rl *ratelimit.Limiter) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if rl == nil {
				next.ServeHTTP(w, r)
				return
			}
			p, ok := auth.FromContext(r.Context())
			if !ok || p == nil {
				next.ServeHTTP(w, r)
				return
			}
			if p.TokenType != "api_key" || p.JTI == "" {
				// JWT path — no per-key limit. Or malformed principal.
				next.ServeHTTP(w, r)
				return
			}
			if p.IsAdmin() {
				next.ServeHTTP(w, r)
				return
			}
			// Key the limiter by the api_key UUID. Same Limiter struct
			// as per-user (token-bucket per-key), zero shared state.
			key := "apikey:" + p.JTI
			if !rl.Allow(key) {
				_, _, resetSec := rl.Snapshot(key)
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
						"reason":              "per_api_key_rate_limit",
						"retry_after_seconds": resetSec,
					},
				})
				return
			}
			limit, remaining, resetSec := rl.Snapshot(key)
			w.Header().Set("X-RateLimit-Limit", strconv.Itoa(limit))
			w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(remaining))
			w.Header().Set("X-RateLimit-Reset", strconv.Itoa(resetSec))
			next.ServeHTTP(w, r)
		})
	}
}
