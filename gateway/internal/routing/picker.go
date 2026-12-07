// Package routing picks the best credential to serve a request when the
// alias resolves to many credentials across many providers.
//
// Background: each LLM provider has its own rate-limit budget. A model
// alias like "claude-sonnet-4-6" can be served simultaneously by
// Anthropic, AWS Bedrock, Google Vertex AI, OpenRouter, etc. Configuring
// the same alias on N providers gives ~N× the effective RPS — but only
// if the dispatcher actually SPREADS traffic, instead of hammering the
// first credential until it 429s and then failing over.
//
// PickBestRoute is the spreader. Per request, in ~200ns flat, no
// allocations, no locks:
//
//  1. Group candidate routes by priority tier (lower = preferred).
//  2. Walk tiers ascending. In each tier:
//     - Skip any credential the health store has marked Blocked.
//     - Among the remaining, pick the one with the smallest live
//     Inflight counter (least-loaded wins).
//     - On exact ties, fall back to the route's original DB order
//     (ResolveAllRoutesForAlias sorts by priority then updated_at desc),
//     which is stable and avoids stampede on identical-load steady state.
//  3. The first non-empty tier wins; lower tiers are pure failover.
//
// The picker is a PURE function over its inputs. It does not increment
// Inflight itself — the caller does that after a successful pick so the
// Inc/Dec lifetime matches the dispatch lifetime exactly (see
// chat.ChatHandler.dispatchWithFailover).
package routing

import (
	"math/rand/v2"

	"github.com/fluxrt/fluxrt/gateway/internal/credentials"
	"github.com/fluxrt/fluxrt/gateway/internal/routehealth"
)

// HealthOracle is what the picker needs from a *routehealth.Store. The
// interface lets unit tests drive the picker with a stub instead of the
// real store.
type HealthOracle interface {
	IsBlocked(credID string) bool
	Inflight(credID string) int64
	LatencyEWMAMs(credID string) float64
}

// RateLimitOracle is the OPTIONAL extension implemented by the
// routehealth.Store. The picker uses it to bias AWAY from credentials
// whose remaining quota is about to deplete, BEFORE they actually
// return 429. Stubs that only implement HealthOracle work too —
// scoring just degrades to load + latency, which is the pre-Layer-4
// behaviour.
type RateLimitOracle interface {
	HealthOracle
	// RateLimitRemaining returns the number of requests the credential
	// still has in its current window. -1 = unknown / no header parsed
	// yet. 0 = will 429 on the next call.
	RateLimitRemaining(credID string) int
}

// score combines load (inflight) + latency + rate-limit-remaining.
//   - Each inflight dispatch ≈ 100 ms equivalent latency cost (load bias).
//   - Latency in ms is added raw (lower is better).
//   - Rate-limit remaining adds a penalty when nearing depletion:
//     remaining = 0  → +10_000 (effectively unselectable)
//     remaining = 1  → +5_000
//     remaining = 2  → +2_000
//     remaining = 3  → +500
//     remaining ≥ 4 or unknown (-1) → 0 (no bias)
//     The numbers are calibrated against typical 60-500 ms upstream
//     latencies: a route with 1 token of headroom looks 5 seconds
//     slower than its competition, which is enough to switch even
//     against a much-slower-but-fresh alternative.
func score(inflight int64, latencyMs float64, rateLimitRemaining int) float64 {
	s := float64(inflight)*100 + latencyMs
	switch {
	case rateLimitRemaining < 0:
		// unknown — no bias
	case rateLimitRemaining == 0:
		s += 10_000
	case rateLimitRemaining == 1:
		s += 5_000
	case rateLimitRemaining == 2:
		s += 2_000
	case rateLimitRemaining == 3:
		s += 500
	}
	return s
}

// rateLimitOf returns the credential's RateLimitRemaining via the
// optional RateLimitOracle interface, or -1 (unknown) when the
// caller-supplied oracle does not implement the extension.
func rateLimitOf(health HealthOracle, credID string) int {
	if h, ok := health.(RateLimitOracle); ok {
		return h.RateLimitRemaining(credID)
	}
	return -1
}

// PickBestRoute returns the optimal route from `routes` under the
// current health state, or (nil, false) if no route is usable. Routes
// MUST be pre-sorted ASC by Priority (the DB query in
// ResolveAllRoutesForAlias already does this).
//
// Returns a pointer into the input slice — do not mutate the slice
// between the call and the dispatch.
func PickBestRoute(routes []credentials.Resolved, health HealthOracle) (*credentials.Resolved, bool) {
	if len(routes) == 0 {
		return nil, false
	}
	i := 0
	for i < len(routes) {
		tierStart := i
		tierPriority := routes[i].Priority
		// Walk the tier window. Score = inflight*100 + latency_ewma_ms +
		// rate_limit_penalty; lower is better. New routes (latency=0,
		// remaining=-1) win first request so they get measured.
		//
		// Tie-break: when two routes share the exact same score (the
		// common case for two freshly-created routes at inflight=0
		// before any dispatch has been measured), pure first-wins
		// makes the picker sticky — under a 100-concurrent burst all
		// 100 callers see the same in-memory state and pick route #1,
		// starving route #2. Reservoir-sample the equal-score
		// candidates so the choice is uniformly distributed across
		// them; once latency / inflight diverge, the score difference
		// takes over and randomness goes back to zero impact.
		var best *credentials.Resolved
		var bestScore float64
		tiesSeen := 0
		for i < len(routes) && routes[i].Priority == tierPriority {
			cand := &routes[i]
			i++
			if health != nil && health.IsBlocked(cand.CredentialID) {
				continue
			}
			var inflight int64
			var latency float64
			rateRem := -1
			if health != nil {
				inflight = health.Inflight(cand.CredentialID)
				latency = health.LatencyEWMAMs(cand.CredentialID)
				rateRem = rateLimitOf(health, cand.CredentialID)
			}
			s := score(inflight, latency, rateRem)
			if best == nil || s < bestScore {
				best = cand
				bestScore = s
				tiesSeen = 1
			} else if s == bestScore {
				tiesSeen++
				// Reservoir-sample: replace `best` with probability
				// 1/tiesSeen. After walking k tied candidates each
				// has been chosen with probability 1/k.
				if rand.IntN(tiesSeen) == 0 {
					best = cand
				}
			}
		}
		if best != nil {
			return best, true
		}
		_ = tierStart
		// Fall through to next tier.
	}
	return nil, false
}

// WalkOrder returns the routes ordered the way the dispatcher should
// actually try them: best-in-top-tier first, then second-best-in-top-tier,
// then top-of-next-tier, etc. Skipped routes (blocked) are dropped.
//
// This is what dispatchWithFailover uses to retry — after the picker's
// initial choice fails, we walk the remaining routes in this same
// load-aware order instead of strict DB priority.
func WalkOrder(routes []credentials.Resolved, health HealthOracle) []*credentials.Resolved {
	if len(routes) == 0 {
		return nil
	}
	out := make([]*credentials.Resolved, 0, len(routes))
	i := 0
	for i < len(routes) {
		tierPriority := routes[i].Priority
		// Collect this tier, sorted by inflight asc.
		tierStart := i
		for i < len(routes) && routes[i].Priority == tierPriority {
			i++
		}
		// Insertion sort by Inflight (asc). Stable. Tier sizes are tiny
		// (typically 1-20) so an O(n²) sort beats sort.Slice's
		// reflection overhead.
		tier := routes[tierStart:i]
		ordered := make([]*credentials.Resolved, 0, len(tier))
		for k := range tier {
			cand := &tier[k]
			if health != nil && health.IsBlocked(cand.CredentialID) {
				continue
			}
			ordered = append(ordered, cand)
		}
		insertionSortByInflight(ordered, health)
		out = append(out, ordered...)
	}
	return out
}

func insertionSortByInflight(rs []*credentials.Resolved, health HealthOracle) {
	if health == nil {
		return
	}
	for i := 1; i < len(rs); i++ {
		j := i
		jScore := score(health.Inflight(rs[j].CredentialID), health.LatencyEWMAMs(rs[j].CredentialID),
			rateLimitOf(health, rs[j].CredentialID))
		for j > 0 {
			prevScore := score(health.Inflight(rs[j-1].CredentialID), health.LatencyEWMAMs(rs[j-1].CredentialID),
				rateLimitOf(health, rs[j-1].CredentialID))
			if prevScore <= jScore {
				break
			}
			rs[j], rs[j-1] = rs[j-1], rs[j]
			j--
		}
	}
}

// FilterByCategory keeps only routes whose credential category is in
// the user plan's allowed list. Lock-free fast path: the categories
// store maintains a precomputed sync.Map per plan, so each `IsAllowed`
// call is one nested map lookup (~20 ns).
//
// gate: the plan-allow oracle (typically *categories.Store).
// planID: the caller's plan_id, "" means anonymous (no filter applied).
// routes: input slice; not mutated. Returns a freshly-allocated slice
// pointer so the caller can hand it to PickBestRoute without risk.
//
// When all routes are filtered out, returns an empty slice (NOT nil)
// so the caller can distinguish "filtered to nothing" from "no routes
// for alias".
type PlanGate interface {
	IsPlanAllowed(planID, credID string) bool
}

func FilterByCategory(routes []credentials.Resolved, gate PlanGate, planID string) []credentials.Resolved {
	if gate == nil || planID == "" {
		return routes // no filter applied (legacy / anonymous)
	}
	out := make([]credentials.Resolved, 0, len(routes))
	for _, r := range routes {
		if gate.IsPlanAllowed(planID, r.CredentialID) {
			out = append(out, r)
		}
	}
	return out
}

// Ensure routehealth.Store satisfies the oracle interfaces at compile
// time. The Store implements RateLimitRemaining(credID) directly so it
// satisfies the optional RateLimitOracle extension too.
var _ HealthOracle = (*routehealth.Store)(nil)
var _ RateLimitOracle = (*routehealth.Store)(nil)
