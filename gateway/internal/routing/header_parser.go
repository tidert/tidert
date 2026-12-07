// Package routing helpers for parsing the rate-limit / retry hints
// upstream providers attach to responses. Used by the chat dispatcher
// to mark credentials blocked with the EXACT wall-clock expiry instead
// of a fixed 30s cooldown, and by the picker to bias away from
// credentials nearing their limit.
//
// Header families supported (most-specific first; first match wins):
//   - Retry-After:               seconds OR HTTP date
//   - X-RateLimit-Reset:         unix seconds (Groq, OpenAI, Anthropic)
//   - X-RateLimit-Reset-After:   seconds (some forks of OpenAI-compat)
//   - X-RateLimit-Remaining:     int >= 0
//   - X-RateLimit-Limit:         int >= 1 (total bucket size)
//   - X-Ratelimit-Reset:         lowercase variant (Anthropic)
//   - anthropic-ratelimit-tokens-reset: ISO-8601 timestamp
package routing

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

// RetryAfter returns the earliest wall-clock time the credential is
// expected to accept traffic again. Falls back to defaultCooldown
// (typically 30s) when no header is parseable, so callers never get
// an unset zero time.
func RetryAfter(h http.Header, defaultCooldown time.Duration) time.Time {
	now := time.Now()

	// HTTP-standard Retry-After: seconds or HTTP date.
	if v := strings.TrimSpace(h.Get("Retry-After")); v != "" {
		if secs, err := strconv.Atoi(v); err == nil && secs >= 0 {
			return now.Add(time.Duration(secs) * time.Second)
		}
		if t, err := http.ParseTime(v); err == nil {
			return t
		}
	}

	// OpenAI / Groq / Anthropic: X-RateLimit-Reset as unix timestamp.
	for _, key := range []string{"X-Ratelimit-Reset", "X-RateLimit-Reset"} {
		if v := strings.TrimSpace(h.Get(key)); v != "" {
			if ts, err := strconv.ParseInt(v, 10, 64); err == nil && ts > 0 {
				return time.Unix(ts, 0)
			}
		}
	}

	// X-RateLimit-Reset-After: relative seconds (float allowed).
	for _, key := range []string{"X-Ratelimit-Reset-After", "X-RateLimit-Reset-After"} {
		if v := strings.TrimSpace(h.Get(key)); v != "" {
			if secs, err := strconv.ParseFloat(v, 64); err == nil && secs >= 0 {
				return now.Add(time.Duration(secs * float64(time.Second)))
			}
		}
	}

	// Anthropic vendor header: ISO-8601 timestamp.
	if v := strings.TrimSpace(h.Get("Anthropic-Ratelimit-Tokens-Reset")); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			return t
		}
	}

	return now.Add(defaultCooldown)
}

// RateLimitWindow parses the (remaining, total, reset_at) tuple from
// upstream response headers. Returns (-1, -1, zero) when no parseable
// header is present, so the caller can distinguish "no data" from
// "limit = 0".
//
// Recognised header names (OpenAI / Anthropic / Groq dialects):
//   - X-RateLimit-Remaining           int  (any case)
//   - X-RateLimit-Limit               int  (any case)
//   - X-RateLimit-Reset               unix or ISO-8601
//   - anthropic-ratelimit-*-remaining (token / request variants)
func RateLimitWindow(h http.Header) (remaining int, total int, resetAt time.Time) {
	remaining = -1
	total = -1

	// Try most generic name first, then vendor-specific fallbacks.
	for _, key := range []string{"X-RateLimit-Remaining", "X-Ratelimit-Remaining"} {
		if v := strings.TrimSpace(h.Get(key)); v != "" {
			if n, err := strconv.Atoi(v); err == nil {
				remaining = n
				break
			}
		}
	}
	if remaining < 0 {
		// Anthropic publishes per-resource buckets; remaining-requests
		// is what we care about for rate-limit signaling.
		if v := strings.TrimSpace(h.Get("Anthropic-Ratelimit-Requests-Remaining")); v != "" {
			if n, err := strconv.Atoi(v); err == nil {
				remaining = n
			}
		}
	}

	for _, key := range []string{"X-RateLimit-Limit", "X-Ratelimit-Limit"} {
		if v := strings.TrimSpace(h.Get(key)); v != "" {
			if n, err := strconv.Atoi(v); err == nil {
				total = n
				break
			}
		}
	}
	if total < 0 {
		if v := strings.TrimSpace(h.Get("Anthropic-Ratelimit-Requests-Limit")); v != "" {
			if n, err := strconv.Atoi(v); err == nil {
				total = n
			}
		}
	}

	// Same parsing logic as RetryAfter for the reset time, but we
	// purposely return zero (not "now + cooldown") when missing so the
	// caller can decide a default.
	for _, key := range []string{"X-Ratelimit-Reset", "X-RateLimit-Reset"} {
		if v := strings.TrimSpace(h.Get(key)); v != "" {
			if ts, err := strconv.ParseInt(v, 10, 64); err == nil && ts > 0 {
				resetAt = time.Unix(ts, 0)
				break
			}
		}
	}
	if resetAt.IsZero() {
		for _, key := range []string{"X-Ratelimit-Reset-After", "X-RateLimit-Reset-After"} {
			if v := strings.TrimSpace(h.Get(key)); v != "" {
				if secs, err := strconv.ParseFloat(v, 64); err == nil && secs >= 0 {
					resetAt = time.Now().Add(time.Duration(secs * float64(time.Second)))
					break
				}
			}
		}
	}
	if resetAt.IsZero() {
		if v := strings.TrimSpace(h.Get("Anthropic-Ratelimit-Requests-Reset")); v != "" {
			if t, err := time.Parse(time.RFC3339, v); err == nil {
				resetAt = t
			}
		}
	}

	return remaining, total, resetAt
}
