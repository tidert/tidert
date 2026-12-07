package server

import (
	nethttp "net/http"
)

// perUserRateLimit enforces the per-account fair-use baseline. It runs AFTER the
// auth middleware (so userIDOf is populated) and only limits real authenticated
// accounts — anonymous traffic is already covered by the per-IP flood net. The
// check is a single lock-free token-bucket op with no I/O, so it never adds
// measurable latency to a request. nil limiter (disabled, e.g. desktop) is a
// pure passthrough.
func (d *Daemon) perUserRateLimit(next nethttp.Handler) nethttp.Handler {
	if d.userLimiter == nil {
		return next
	}
	return nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
		uid := userIDOf(r.Context())
		if uid != "" && uid != "anonymous" && !d.userLimiter.Allow(uid) {
			w.Header().Set("Retry-After", "1")
			writeError(w, nethttp.StatusTooManyRequests, "rate_limited",
				"You're sending requests a little too fast — please slow down and try again.")
			return
		}
		next.ServeHTTP(w, r)
	})
}
