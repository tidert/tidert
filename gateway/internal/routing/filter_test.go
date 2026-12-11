package routing

import (
	"testing"

	"github.com/tidert/tidert/gateway/internal/credentials"
)

// fakePlanGate stubs categories.Store. It encodes the same semantics as
// the production store: planID="" means "no filter applied" (the
// FilterByCategory function short-circuits before calling IsPlanAllowed),
// and planID with NO entry in allowed means "every cred allowed"
// (unrestricted / NULL allowed_categories in DB). A planID WITH an
// entry returns the precomputed allowlist.
type fakePlanGate struct {
	// allowed[planID] = set of allowed credIDs. Plans absent from this map
	// represent the "unrestricted / NULL allowed_categories" case where
	// IsPlanAllowed returns true unconditionally.
	allowed map[string]map[string]bool
}

func (g *fakePlanGate) IsPlanAllowed(planID, credID string) bool {
	if planID == "" {
		return true
	}
	set, ok := g.allowed[planID]
	if !ok {
		return true // legacy NULL — no allowlist registered
	}
	return set[credID]
}

func mkResolvedRoutes(specs ...struct {
	id       string
	priority int
	category string
}) []credentials.Resolved {
	out := make([]credentials.Resolved, 0, len(specs))
	for _, s := range specs {
		out = append(out, credentials.Resolved{
			CredentialID: s.id,
			Priority:     s.priority,
			Category:     s.category,
		})
	}
	return out
}

// ── FilterByCategory unit tests ────────────────────────────────────

func TestFilterByCategory_NilGate_LegacyPassthrough(t *testing.T) {
	routes := mkResolvedRoutes(
		struct {
			id       string
			priority int
			category string
		}{"a", 0, "boris"},
		struct {
			id       string
			priority int
			category string
		}{"b", 0, "free"},
	)
	got := FilterByCategory(routes, nil, "any-plan")
	if len(got) != 2 {
		t.Fatalf("nil gate must keep all routes (legacy passthrough), got %d", len(got))
	}
}

func TestFilterByCategory_EmptyPlanID_AnonymousPassthrough(t *testing.T) {
	gate := &fakePlanGate{allowed: map[string]map[string]bool{
		"boris-plan": {"a": true},
	}}
	routes := mkResolvedRoutes(
		struct {
			id       string
			priority int
			category string
		}{"a", 0, "boris"},
		struct {
			id       string
			priority int
			category string
		}{"b", 0, "free"},
	)
	got := FilterByCategory(routes, gate, "")
	if len(got) != 2 {
		t.Fatalf("empty planID = anonymous, must keep all, got %d", len(got))
	}
}

func TestFilterByCategory_PlanWithNullAllowlist_KeepsAll(t *testing.T) {
	// "free-legacy" plan has no entry in the gate -> NULL allowed_categories.
	// Every credential reachable. This is the bug we patched: prior to the
	// chat.go fallback fix, a plan with allowed_categories=NULL would still
	// catch random catch-all credentials. The unit-level invariant stays:
	// when the gate says "allowed", the filter keeps the route.
	gate := &fakePlanGate{allowed: map[string]map[string]bool{
		// "free-legacy" intentionally absent
	}}
	routes := mkResolvedRoutes(
		struct {
			id       string
			priority int
			category string
		}{"a", 0, "boris"},
		struct {
			id       string
			priority int
			category string
		}{"b", 0, ""},
	)
	got := FilterByCategory(routes, gate, "free-legacy")
	if len(got) != 2 {
		t.Fatalf("plan with no allowlist registered = NULL = unrestricted, got %d", len(got))
	}
}

func TestFilterByCategory_StrictSingleCategoryMatch(t *testing.T) {
	// boris-plan only allows credentials tagged "boris" -> gate's allowlist
	// contains only the boris-tagged cred IDs.
	gate := &fakePlanGate{allowed: map[string]map[string]bool{
		"boris-plan": {"a": true}, // only "a" is boris-tagged
	}}
	routes := mkResolvedRoutes(
		struct {
			id       string
			priority int
			category string
		}{"a", 0, "boris"},
		struct {
			id       string
			priority int
			category string
		}{"b", 0, "free"},
		struct {
			id       string
			priority int
			category string
		}{"c", 0, "enterprise"},
	)
	got := FilterByCategory(routes, gate, "boris-plan")
	if len(got) != 1 || got[0].CredentialID != "a" {
		t.Fatalf("strict filter must keep only 'a', got %v", got)
	}
}

func TestFilterByCategory_LockedPlan_ReturnsEmpty(t *testing.T) {
	// A plan with allowed_categories=[] (empty array, not NULL) is "locked".
	// The gate registers it with an empty set; everything filtered out.
	gate := &fakePlanGate{allowed: map[string]map[string]bool{
		"locked-plan": {}, // empty set, no cred allowed
	}}
	routes := mkResolvedRoutes(
		struct {
			id       string
			priority int
			category string
		}{"a", 0, "boris"},
		struct {
			id       string
			priority int
			category string
		}{"b", 0, "free"},
	)
	got := FilterByCategory(routes, gate, "locked-plan")
	if len(got) != 0 {
		t.Fatalf("locked plan must filter everything, got %v", got)
	}
	// CRITICAL: must be a freshly-allocated EMPTY slice, NOT nil. The chat
	// handler distinguishes "filtered to empty" (plan locked) from "no
	// routes for alias" (which would be nil from upstream).
	if got == nil {
		t.Fatalf("locked plan must return empty slice, not nil — chat handler distinguishes the two")
	}
}

func TestFilterByCategory_MultiTierPlan_KeepsMultiple(t *testing.T) {
	// Enterprise plan whitelists premium + byok + fallback.
	gate := &fakePlanGate{allowed: map[string]map[string]bool{
		"enterprise": {"a": true, "c": true, "d": true},
	}}
	routes := mkResolvedRoutes(
		struct {
			id       string
			priority int
			category string
		}{"a", 0, "premium"},
		struct {
			id       string
			priority int
			category string
		}{"b", 0, "free"},
		struct {
			id       string
			priority int
			category string
		}{"c", 1, "byok"},
		struct {
			id       string
			priority int
			category string
		}{"d", 1, "fallback"},
	)
	got := FilterByCategory(routes, gate, "enterprise")
	if len(got) != 3 {
		t.Fatalf("multi-tier plan must keep 3 (a/c/d), got %d", len(got))
	}
	// Priority order MUST be preserved (downstream PickBestRoute relies on it).
	if got[0].CredentialID != "a" {
		t.Fatalf("priority order must be preserved, got[0]=%s", got[0].CredentialID)
	}
}

func TestFilterByCategory_DoesNotMutateInput(t *testing.T) {
	gate := &fakePlanGate{allowed: map[string]map[string]bool{
		"boris-plan": {"a": true},
	}}
	routes := mkResolvedRoutes(
		struct {
			id       string
			priority int
			category string
		}{"a", 0, "boris"},
		struct {
			id       string
			priority int
			category string
		}{"b", 0, "free"},
	)
	originalLen := len(routes)
	originalFirst := routes[0].CredentialID
	_ = FilterByCategory(routes, gate, "boris-plan")
	if len(routes) != originalLen || routes[0].CredentialID != originalFirst {
		t.Fatalf("filter must not mutate input")
	}
}

// ── End-to-end picker invariants (Filter + PickBest combined) ───────

func TestFilterThenPick_BorisPlanWithSingleBorisCredAndOneOther(t *testing.T) {
	// Replicates the user's prod scenario:
	//   boris-plan.allowed_categories = ["boris"]
	//   Two xiaomi-mimo credentials: Xiaomi-Boris (category=boris) and
	//   Production (category=enterprise).
	// After filter + pick, dispatch MUST land on Xiaomi-Boris.
	gate := &fakePlanGate{allowed: map[string]map[string]bool{
		"boris-plan": {"xiaomi-boris": true},
	}}
	candidates := mkResolvedRoutes(
		struct {
			id       string
			priority int
			category string
		}{"xiaomi-boris", 0, "boris"},
		struct {
			id       string
			priority int
			category string
		}{"xiaomi-production", 0, "enterprise"},
	)
	filtered := FilterByCategory(candidates, gate, "boris-plan")
	pick, ok := PickBestRoute(filtered, &fakeHealth{})
	if !ok {
		t.Fatalf("picker must succeed, got ok=false")
	}
	if pick.CredentialID != "xiaomi-boris" {
		t.Fatalf("boris-plan must route to xiaomi-boris, got %s", pick.CredentialID)
	}
}

func TestFilterThenPick_NullAllowlistAllowsCatchAllToWin(t *testing.T) {
	// Plan with no allowlist (NULL) - this was the BUG. The picker
	// receives ALL credentials and picks by health score; a catch-all
	// credential with high score wins regardless of tier.
	// Post-fix behaviour: the gate returns "allowed" for everything, and
	// the picker chooses by health alone. We test the *invariant*: the
	// filter does NOT discriminate by tier when there's no allowlist.
	gate := &fakePlanGate{allowed: map[string]map[string]bool{}}
	candidates := mkResolvedRoutes(
		struct {
			id       string
			priority int
			category string
		}{"boris-key", 0, "boris"},
		struct {
			id       string
			priority int
			category string
		}{"catch-all-key", 0, ""},
	)
	filtered := FilterByCategory(candidates, gate, "unrestricted-plan")
	if len(filtered) != 2 {
		t.Fatalf("unrestricted plan must keep both (legacy NULL behaviour), got %d", len(filtered))
	}
	// PickBestRoute is health-driven; force catch-all to win via inflight=0
	// vs boris-key inflight=10. Confirms the picker isn't category-aware.
	h := &fakeHealth{inflight: map[string]int64{"boris-key": 10, "catch-all-key": 0}}
	pick, _ := PickBestRoute(filtered, h)
	if pick.CredentialID != "catch-all-key" {
		t.Fatalf("under NULL allowlist + health-driven pick, catch-all wins, got %s", pick.CredentialID)
	}
}

func TestFilterThenPick_LockedPlanYieldsNoPick(t *testing.T) {
	// A locked plan (allowed_categories=[]) -> filter returns empty ->
	// picker returns (nil, false) -> chat handler should bail rather than
	// dispatch.
	gate := &fakePlanGate{allowed: map[string]map[string]bool{
		"locked-plan": {},
	}}
	candidates := mkResolvedRoutes(
		struct {
			id       string
			priority int
			category string
		}{"any-key", 0, "free"},
	)
	filtered := FilterByCategory(candidates, gate, "locked-plan")
	_, ok := PickBestRoute(filtered, &fakeHealth{})
	if ok {
		t.Fatalf("locked plan -> filtered to empty -> picker must report (nil,false), got ok=true")
	}
}

func TestFilterThenPick_HealthBlockedWithinAllowedTier(t *testing.T) {
	// Plan allows two boris keys, the picker's preferred one is currently
	// blocked (rate-limited upstream), so the sibling must win.
	gate := &fakePlanGate{allowed: map[string]map[string]bool{
		"boris-plan": {"boris-1": true, "boris-2": true},
	}}
	candidates := mkResolvedRoutes(
		struct {
			id       string
			priority int
			category string
		}{"boris-1", 0, "boris"},
		struct {
			id       string
			priority int
			category string
		}{"boris-2", 0, "boris"},
	)
	filtered := FilterByCategory(candidates, gate, "boris-plan")
	h := &fakeHealth{
		blocked:  map[string]bool{"boris-1": true},
		inflight: map[string]int64{"boris-2": 0},
	}
	pick, ok := PickBestRoute(filtered, h)
	if !ok || pick.CredentialID != "boris-2" {
		t.Fatalf("blocked sibling must skip, boris-2 wins, got %v ok=%v", pick, ok)
	}
}

func TestFilterThenPick_CrossTierFailoverRespectsCategory(t *testing.T) {
	// Plan whitelists only "boris" category. There's a boris key at
	// priority 0 (blocked) and a tier-1 fallback in a DIFFERENT category
	// (enterprise). The picker MUST NOT fall through to the enterprise
	// fallback because the plan doesn't whitelist it.
	gate := &fakePlanGate{allowed: map[string]map[string]bool{
		"boris-plan": {"boris-blocked": true},
	}}
	candidates := mkResolvedRoutes(
		struct {
			id       string
			priority int
			category string
		}{"boris-blocked", 0, "boris"},
		struct {
			id       string
			priority int
			category string
		}{"enterprise-fallback", 1, "enterprise"},
	)
	filtered := FilterByCategory(candidates, gate, "boris-plan")
	// After filter, only boris-blocked remains. It IS blocked. Picker -> (nil,false).
	h := &fakeHealth{blocked: map[string]bool{"boris-blocked": true}}
	_, ok := PickBestRoute(filtered, h)
	if ok {
		t.Fatalf("filter excluded enterprise-fallback by category — picker must return false, not fall through")
	}
}
