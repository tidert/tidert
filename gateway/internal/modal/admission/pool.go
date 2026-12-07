// Package admission implements per-modality bounded concurrency.
//
// The gateway-modal-go process MUST not let one runaway modality
// (e.g. a viral image-gen burst) starve another (e.g. real-time TTS
// streaming). Each modality (audio, image, video) gets its own
// counting semaphore so saturation in one bucket NEVER blocks a
// caller in a different bucket.
//
// Backpressure model: TRY-acquire. If the bucket is at capacity, we
// fail FAST with a 503 + Retry-After hint instead of queueing. Queueing
// would amplify tail latency under load (a request arriving when the
// pool is full doesn't know how long the wait is, and a 30s wait for
// a TTS chunk is worse than a 503 + client retry-with-jitter).
//
// What admission DOES NOT do:
//   - It is a counter, not a worker pool. Each admitted request runs
//     in its own goroutine spawned by net/http. The Go scheduler is
//     fully capable of N=10K concurrent goroutines on a single host;
//     admission only enforces the upper bound.
//   - It does not implement fairness or priority. First-come,
//     first-admitted. If you need user-level fairness (e.g. one user
//     cannot starve another), add a per-user counter on TOP of this.
package admission

import (
	"context"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"golang.org/x/sync/semaphore"
)

// Pool is a tagged counting semaphore. The tag is purely cosmetic
// (logs, metrics) and never affects behaviour.
type Pool struct {
	name     string
	sem      *semaphore.Weighted
	capacity int64
	// retryAfter is the value (seconds) we suggest to clients we
	// reject. Tuned by modality: TTS short retries are fine, video-gen
	// retries should back off harder.
	retryAfter int

	// Observability — atomic counters so /healthz can publish them
	// cheaply.
	admitted atomic.Uint64
	rejected atomic.Uint64
}

func New(name string, capacity int64, retryAfter int) *Pool {
	if capacity <= 0 {
		capacity = 1
	}
	if retryAfter <= 0 {
		retryAfter = 1
	}
	return &Pool{
		name:       name,
		sem:        semaphore.NewWeighted(capacity),
		capacity:   capacity,
		retryAfter: retryAfter,
	}
}

// Try acquires one slot WITHOUT blocking. Returns a release func +
// `ok=true` on success, or `nil, false` if the pool is saturated. The
// release MUST be called when the request finishes (use defer).
func (p *Pool) Try() (release func(), ok bool) {
	if !p.sem.TryAcquire(1) {
		p.rejected.Add(1)
		return nil, false
	}
	p.admitted.Add(1)
	return func() { p.sem.Release(1) }, true
}

// Acquire blocks until a slot is free or ctx is cancelled. Use ONLY
// for code paths where queueing is actually correct (background
// workers, batch jobs). HTTP handlers should call Try and 503 on
// failure.
func (p *Pool) Acquire(ctx context.Context) (release func(), err error) {
	if err := p.sem.Acquire(ctx, 1); err != nil {
		p.rejected.Add(1)
		return nil, err
	}
	p.admitted.Add(1)
	return func() { p.sem.Release(1) }, nil
}

// Stats returns a snapshot for /healthz.
type Stats struct {
	Name       string `json:"name"`
	Capacity   int64  `json:"capacity"`
	Admitted   uint64 `json:"admitted_total"`
	Rejected   uint64 `json:"rejected_total"`
	RetryAfter int    `json:"retry_after_s"`
}

func (p *Pool) Stats() Stats {
	return Stats{
		Name:       p.name,
		Capacity:   p.capacity,
		Admitted:   p.admitted.Load(),
		Rejected:   p.rejected.Load(),
		RetryAfter: p.retryAfter,
	}
}

// Middleware wraps an HTTP handler so the request is rejected with
// 503 + Retry-After when the pool is saturated. Call once per route
// group, passing the pool dedicated to that modality.
func (p *Pool) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		release, ok := p.Try()
		if !ok {
			w.Header().Set("Retry-After", strconv.Itoa(p.retryAfter))
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"detail":{"code":"saturated","reason":"modality at capacity, retry shortly","modality":"` + p.name + `"}}`))
			return
		}
		defer release()
		next.ServeHTTP(w, r)
	})
}

// Touch updates the rejected counter to mark a synthetic timeout for
// long-running jobs we had to abort because of upstream slowness. Kept
// outside of Try/Acquire so the bookkeeping stays linear with what
// actually happened (admitted + completed → eventually released).
func (p *Pool) Touch(rejected bool) {
	if rejected {
		p.rejected.Add(1)
	}
}

// Now is here only so tests can swap it. Production keeps it pinned to
// time.Now.
var Now = time.Now
