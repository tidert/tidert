// Package routehealth tracks per-credential dispatch health in RAM.
//
// On the chat hot path the dispatcher calls Lookup(credID) (lock-free
// sync.Map read) to decide whether to skip a route. The route prober and
// the dispatcher itself feed the store via MarkSuccess / MarkFailure /
// MarkBlocked. Zero DB IO; the store is rebuilt from probes after a
// restart.
package routehealth

import (
	"math"
	"sync"
	"sync/atomic"
	"time"
)

// Health is a snapshot of one credential's recent dispatch outcomes.
//
// The struct is copied on Lookup() so callers can read its fields without
// holding a lock. Writers always do compare-and-store on the parent map,
// not in-place mutation, so concurrent readers never see torn state.
type Health struct {
	CredID           string
	Blocked          bool
	BlockedUntil     time.Time
	BlockReason      string
	ConsecutiveFails int
	TotalDispatched  int64
	Consecutive429s  int
	LastError        string
	LastSuccessAt    time.Time
	LastFailureAt    time.Time
	LastCheckedAt    time.Time
	Inflight         int64
	// Live rate-limit window state parsed from upstream response
	// headers (Retry-After, X-RateLimit-Remaining, X-RateLimit-Reset).
	// The picker uses RateLimitRemaining to bias AWAY from credentials
	// about to 429, before they actually do. -1 = unknown / not parsed.
	RateLimitRemaining int
	RateLimitTotal     int
	RateLimitResetAt   time.Time
}

// Store is the goroutine-safe in-memory health table. Concurrent reads use
// sync.Map's lock-free path; writes serialise per-key via the writeMu set
// so two callers updating the same credential don't lose updates.
//
// Inflight gets a dedicated atomic.Int64 keyed in a separate sync.Map so
// the dispatcher's hot path (IncInflight before request, DecInflight on
// completion) is one atomic.Add per call — no mutex, no struct copy.
// The slower mutex path is only taken by MarkSuccess / MarkFailure /
// MarkBlocked, which run after the upstream response and don't compete
// with the picker's high-frequency reads.
type Store struct {
	entries  sync.Map // credID(string) -> *atomic.Pointer[Health]
	inflight sync.Map // credID(string) -> *atomic.Int64
	// latencyEWMA holds the exponentially-weighted moving average of
	// successful-dispatch latency in milliseconds per credential, packed
	// as math.Float64bits in a uint64 so atomic loads/stores are
	// lock-free. Updated on every successful dispatch via RecordLatency.
	// The picker uses this in its scoring function to prefer faster
	// providers when load is comparable.
	latencyEWMA sync.Map // credID(string) -> *atomic.Uint64
	writeMu     sync.Map // credID(string) -> *sync.Mutex (per-key serialisation)
}

func New() *Store {
	return &Store{}
}

// inflightCounter returns the per-credential atomic counter, creating
// it on first use via LoadOrStore. Lock-free fast path; the slow path
// allocates once per credential.
func (s *Store) inflightCounter(credID string) *atomic.Int64 {
	if v, ok := s.inflight.Load(credID); ok {
		return v.(*atomic.Int64)
	}
	fresh := &atomic.Int64{}
	if actual, loaded := s.inflight.LoadOrStore(credID, fresh); loaded {
		return actual.(*atomic.Int64)
	}
	return fresh
}

// Inflight reports the current concurrent dispatches against the
// credential. Lock-free, single atomic load. The routing picker calls
// this once per candidate route on every request, so it MUST stay
// hot-path cheap.
func (s *Store) Inflight(credID string) int64 {
	if v, ok := s.inflight.Load(credID); ok {
		return v.(*atomic.Int64).Load()
	}
	return 0
}

// latencyCounter returns the per-credential atomic-packed EWMA storage.
// Created lazily on first record. Lock-free fast path.
func (s *Store) latencyCounter(credID string) *atomic.Uint64 {
	if v, ok := s.latencyEWMA.Load(credID); ok {
		return v.(*atomic.Uint64)
	}
	fresh := &atomic.Uint64{}
	if actual, loaded := s.latencyEWMA.LoadOrStore(credID, fresh); loaded {
		return actual.(*atomic.Uint64)
	}
	return fresh
}

// RateLimitRemaining returns the last-observed remaining request count
// in the credential's current rate-limit window. -1 = unknown (no
// upstream header has been parsed yet, OR the credential has not been
// dispatched since boot). Used by the routing picker to bias away
// from credentials near depletion BEFORE they 429.
func (s *Store) RateLimitRemaining(credID string) int {
	h := s.Lookup(credID)
	if h == nil {
		return -1
	}
	if h.RateLimitTotal < 0 && h.RateLimitRemaining < 0 {
		return -1
	}
	return h.RateLimitRemaining
}

// LatencyEWMAMs returns the credential's exponentially-weighted moving
// average dispatch latency, in milliseconds. Zero means no successful
// dispatch has been observed yet — picker treats this as "give it a
// chance, fastest by default" so new routes are not starved.
func (s *Store) LatencyEWMAMs(credID string) float64 {
	if v, ok := s.latencyEWMA.Load(credID); ok {
		return math.Float64frombits(v.(*atomic.Uint64).Load())
	}
	return 0
}

// RecordLatency feeds one observation into the EWMA. Alpha=0.2 strikes
// a balance: a 50 ms blip on an otherwise 200 ms provider only shifts
// the score ~7 % (won't flip routing), but a sustained shift settles
// within ~15 dispatches. Adjust if you need stickier or twitchier
// behaviour.
//
// Lock-free CAS loop on math.Float64bits — no mutex, no Health struct
// copy. Caller is expected to pass elapsed wall-clock ms from the
// dispatch.
const latencyAlpha = 0.2

func (s *Store) RecordLatency(credID string, elapsedMs float64) {
	if elapsedMs < 0 {
		return
	}
	c := s.latencyCounter(credID)
	for {
		old := c.Load()
		oldVal := math.Float64frombits(old)
		var next float64
		if oldVal == 0 {
			// First sample wins outright — gives a real datapoint
			// faster than easing in from 0 over 20 dispatches.
			next = elapsedMs
		} else {
			next = oldVal*(1-latencyAlpha) + elapsedMs*latencyAlpha
		}
		if c.CompareAndSwap(old, math.Float64bits(next)) {
			return
		}
	}
}

// Lookup returns a snapshot of the credential's current health, or nil if
// nothing has been recorded yet. Lock-free. The returned snapshot is a
// COPY — modifying it does not affect the store. Inflight is merged
// from the live atomic counter.
func (s *Store) Lookup(credID string) *Health {
	v, ok := s.entries.Load(credID)
	if !ok {
		if inf := s.Inflight(credID); inf > 0 {
			return &Health{CredID: credID, Inflight: inf}
		}
		return nil
	}
	ptr := v.(*atomic.Pointer[Health])
	h := ptr.Load()
	if h == nil {
		return nil
	}
	cp := *h
	cp.Inflight = s.Inflight(credID)
	return &cp
}

// IsBlocked is a fast yes/no on whether the dispatcher should skip a
// credential. Returns false when nothing is known about the credential
// (give it a chance).
func (s *Store) IsBlocked(credID string) bool {
	h := s.Lookup(credID)
	if h == nil || !h.Blocked {
		return false
	}
	if h.BlockedUntil.IsZero() {
		return true
	}
	return time.Now().Before(h.BlockedUntil)
}

func (s *Store) lockKey(credID string) *sync.Mutex {
	if v, ok := s.writeMu.Load(credID); ok {
		return v.(*sync.Mutex)
	}
	m := &sync.Mutex{}
	if actual, loaded := s.writeMu.LoadOrStore(credID, m); loaded {
		return actual.(*sync.Mutex)
	}
	return m
}

func (s *Store) update(credID string, fn func(*Health)) {
	mu := s.lockKey(credID)
	mu.Lock()
	defer mu.Unlock()

	var ptr *atomic.Pointer[Health]
	if v, ok := s.entries.Load(credID); ok {
		ptr = v.(*atomic.Pointer[Health])
	} else {
		fresh := &atomic.Pointer[Health]{}
		if actual, loaded := s.entries.LoadOrStore(credID, fresh); loaded {
			ptr = actual.(*atomic.Pointer[Health])
		} else {
			ptr = fresh
		}
	}
	cur := ptr.Load()
	var next Health
	if cur != nil {
		next = *cur
	} else {
		// Fresh entries: rate-limit fields default to -1 ("unknown")
		// so the picker score function can distinguish "no headers
		// parsed yet" from "remaining = 0" (about to 429).
		next = Health{
			CredID:             credID,
			RateLimitRemaining: -1,
			RateLimitTotal:     -1,
		}
	}
	fn(&next)
	ptr.Store(&next)
}

// MarkSuccess clears the failure counters and lifts any short-cooldown
// block. Sticky blocks set with an explicit BlockedUntil > now stay in
// place until their expiry.
func (s *Store) MarkSuccess(credID string) {
	now := time.Now()
	s.update(credID, func(h *Health) {
		h.ConsecutiveFails = 0
		h.Consecutive429s = 0
		h.LastError = ""
		h.LastSuccessAt = now
		h.LastCheckedAt = now
		h.TotalDispatched++
		// Only lift the block if it expired (sticky blocks must run their clock).
		if !h.BlockedUntil.IsZero() && now.After(h.BlockedUntil) {
			h.Blocked = false
			h.BlockedUntil = time.Time{}
			h.BlockReason = ""
		}
	})
}

// MarkFailure records an upstream error. Auto-applies a 30 s cooldown
// after 3 consecutive failures so the dispatcher routes around it on
// the next request.
func (s *Store) MarkFailure(credID string, errClass, errMsg string, upstreamStatus int) {
	now := time.Now()
	s.update(credID, func(h *Health) {
		h.ConsecutiveFails++
		if upstreamStatus == 429 {
			h.Consecutive429s++
		}
		h.LastError = errMsg
		h.LastFailureAt = now
		h.LastCheckedAt = now
		h.TotalDispatched++
		if h.ConsecutiveFails >= 3 && (h.BlockedUntil.IsZero() || now.After(h.BlockedUntil)) {
			h.Blocked = true
			h.BlockedUntil = now.Add(30 * time.Second)
			h.BlockReason = errClass
		}
	})
}

// Reset clears the block state for one credential. Used by the
// `POST /admin/routes/{id}/unblock` admin endpoint so an operator can
// force a credential back online ahead of its cooldown. Counters
// (TotalDispatched, LastSuccessAt, etc.) are preserved so historical
// metrics aren't lost; only the gating state flips.
func (s *Store) Reset(credID string) {
	s.update(credID, func(h *Health) {
		h.Blocked = false
		h.BlockedUntil = time.Time{}
		h.BlockReason = ""
		h.ConsecutiveFails = 0
		h.Consecutive429s = 0
		h.LastError = ""
		h.LastCheckedAt = time.Now()
	})
}

// UpdateRateLimit records the latest rate-limit window state parsed
// from an upstream response. Called on EVERY response (success or
// failure) so the picker can score "this route is fine now but about
// to limit" lower than "this route has plenty of room". Pass -1 for
// remaining/total to mark "unknown / header missing".
func (s *Store) UpdateRateLimit(credID string, remaining, total int, resetAt time.Time) {
	s.update(credID, func(h *Health) {
		h.RateLimitRemaining = remaining
		h.RateLimitTotal = total
		h.RateLimitResetAt = resetAt
	})
}

// MarkFailureWithPolicy is the policy-aware variant of MarkFailure.
// Uses the per-category fail-fast threshold (default = 3) instead of
// the hardcoded 3. Free tier passes 1, enterprise passes 5, etc.
// Cooldown defaults to 30s when cooldownS<=0.
func (s *Store) MarkFailureWithPolicy(credID, errClass, errMsg string, upstreamStatus int, failsBeforeBlock int, cooldownS int) {
	if failsBeforeBlock <= 0 {
		failsBeforeBlock = 3
	}
	if cooldownS <= 0 {
		cooldownS = 30
	}
	now := time.Now()
	s.update(credID, func(h *Health) {
		h.ConsecutiveFails++
		if upstreamStatus == 429 {
			h.Consecutive429s++
		}
		h.LastError = errMsg
		h.LastFailureAt = now
		h.LastCheckedAt = now
		h.TotalDispatched++
		if h.ConsecutiveFails >= failsBeforeBlock && (h.BlockedUntil.IsZero() || now.After(h.BlockedUntil)) {
			h.Blocked = true
			h.BlockedUntil = now.Add(time.Duration(cooldownS) * time.Second)
			h.BlockReason = errClass
		}
	})
}

// MarkBlocked is the explicit sticky block path (e.g. 401 invalid key,
// 402 out of credit). Until is wall-clock expiry; pass zero for a
// permanent-until-restart block.
func (s *Store) MarkBlocked(credID string, until time.Time, reason string) {
	s.update(credID, func(h *Health) {
		h.Blocked = true
		h.BlockedUntil = until
		h.BlockReason = reason
		h.LastFailureAt = time.Now()
	})
}

// IncInflight / DecInflight track concurrent dispatches per credential.
// One atomic.Add — no mutex, no Health struct copy. Safe to call from
// the chat hot path at any rate. Bifrost has its own pool semantics
// but we keep this counter for load-aware routing + the admin health
// endpoint.
func (s *Store) IncInflight(credID string) {
	s.inflightCounter(credID).Add(1)
}

func (s *Store) DecInflight(credID string) {
	c := s.inflightCounter(credID)
	// Defend against underflow if a dec ever races a counter reset.
	if c.Add(-1) < 0 {
		c.Store(0)
	}
}

// All returns a snapshot of every tracked credential's health. Used by
// /admin/credentials/health. Inflight is pulled from the separate atomic
// counter so the value is fresh even when no MarkSuccess / MarkFailure
// call has flushed since the last Inc/Dec.
func (s *Store) All() map[string]*Health {
	out := make(map[string]*Health)
	s.entries.Range(func(k, v any) bool {
		ptr := v.(*atomic.Pointer[Health])
		if h := ptr.Load(); h != nil {
			cp := *h
			cp.Inflight = s.Inflight(k.(string))
			out[k.(string)] = &cp
		}
		return true
	})
	// Surface credentials that have only ever had inflight activity
	// (no MarkSuccess / MarkFailure yet) so admin views still show them.
	s.inflight.Range(func(k, v any) bool {
		credID := k.(string)
		if _, already := out[credID]; already {
			return true
		}
		out[credID] = &Health{
			CredID:   credID,
			Inflight: v.(*atomic.Int64).Load(),
		}
		return true
	})
	return out
}
