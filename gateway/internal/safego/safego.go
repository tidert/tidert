// Package safego wraps every background goroutine in a recover() so a
// single panic anywhere in the codebase cannot crash the whole gateway
// process. Without this, a nil-pointer deref in a 60-second route
// prober loop would tear down a server that's actively serving 5K
// req/s on a healthy hot path.
//
// Two variants:
//
//   - Go(name, fn): fire-and-forget. Recovers panic, logs with stack,
//     bumps the SafegoPanics counter. Goroutine exits normally on
//     panic (does NOT restart). Use for short-lived workers like
//     "flush this single thing to DB" or "send NOTIFY".
//
//   - GoForever(ctx, name, fn): long-lived loop. Recovers, logs,
//     then RESTARTS the function with exponential backoff (1 s →
//     30 s cap). Exits cleanly when ctx is cancelled. Use for the
//     route prober, OAuth refresher, quota loops, cluster_sync
//     listener — anything where the goroutine MUST stay alive for
//     the gateway to function correctly.
//
// The recover() lives at goroutine scope, NOT around individual ops
// inside the goroutine. That's intentional: per-op recover() would
// hide the panic site in noise, while goroutine-scope recover() lets
// us log once with the full stack and move on.
package safego

import (
	"context"
	"runtime/debug"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/tidert/tidert/gateway/internal/metrics"
)

// Go spawns `fn` in a new goroutine with panic recovery. Single-shot:
// the goroutine exits when fn returns or panics; it does NOT restart.
//
// Use for background tasks that are individually idempotent and
// not load-bearing for the gateway's correctness (e.g. NOTIFY emit,
// usage event flush, side-effect logging).
func Go(name string, fn func()) {
	go func() {
		defer recoverAndLog(name)
		fn()
	}()
}

// GoForever spawns `fn` in a new goroutine and RESTARTS it on panic
// with exponential backoff (1 s, 2 s, 4 s, ... capped at 30 s). The
// backoff resets to 1 s after fn runs for at least 1 minute without
// panicking — that's the signal that whatever bug caused the panic
// is no longer firing.
//
// Returns immediately. Use for load-bearing long-lived loops where
// "goroutine died and stayed dead" is unacceptable (route prober,
// quota engine, cluster_sync listener, OAuth refresher).
func GoForever(ctx context.Context, name string, fn func()) {
	go func() {
		const minHealthyRun = time.Minute
		const minBackoff = time.Second
		const maxBackoff = 30 * time.Second

		backoff := minBackoff
		for {
			if ctx.Err() != nil {
				return
			}
			startedAt := time.Now()
			runOnce(name, fn)
			if ctx.Err() != nil {
				return
			}
			// If fn ran for at least minHealthyRun, the previous
			// backoff was successful — reset to 1 s.
			if time.Since(startedAt) >= minHealthyRun {
				backoff = minBackoff
			}
			log.Warn().
				Str("worker", name).
				Dur("backoff", backoff).
				Msg("safego: goroutine restarting after exit/panic")
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			backoff *= 2
			if backoff > maxBackoff {
				backoff = maxBackoff
			}
		}
	}()
}

// runOnce executes fn with panic recovery. Separated from GoForever
// so the deferred recover() runs at function-scope (not loop-scope),
// which means the stack trace points at fn's call site rather than
// somewhere inside the outer loop.
func runOnce(name string, fn func()) {
	defer recoverAndLog(name)
	fn()
}

// recoverAndLog is the shared recovery point. Bumps a Prometheus
// counter so Grafana can surface "goroutine X panicked Y times" even
// if no one is reading the logs.
func recoverAndLog(name string) {
	rec := recover()
	if rec == nil {
		return
	}
	stack := string(debug.Stack())
	log.Error().
		Str("worker", name).
		Interface("panic", rec).
		Str("stack", stack).
		Msg("safego: goroutine panicked — recovering, process keeps running")
	metrics.SafegoPanics.WithLabelValues(name).Inc()
}
