package routing

import (
	"testing"

	"github.com/tidert/tidert/gateway/internal/credentials"
)

// fakeHealth is a HealthOracle stub for tests.
type fakeHealth struct {
	blocked  map[string]bool
	inflight map[string]int64
	latency  map[string]float64
}

func (f *fakeHealth) IsBlocked(id string) bool        { return f.blocked[id] }
func (f *fakeHealth) Inflight(id string) int64        { return f.inflight[id] }
func (f *fakeHealth) LatencyEWMAMs(id string) float64 { return f.latency[id] }

func mkRoutes(specs ...struct {
	id       string
	priority int
}) []credentials.Resolved {
	out := make([]credentials.Resolved, 0, len(specs))
	for _, s := range specs {
		out = append(out, credentials.Resolved{
			CredentialID: s.id,
			Priority:     s.priority,
		})
	}
	return out
}

func TestPickBestRoute_EmptyRoutesReturnsFalse(t *testing.T) {
	got, ok := PickBestRoute(nil, &fakeHealth{})
	if got != nil || ok {
		t.Fatalf("nil/empty must return (nil,false) got=%v ok=%v", got, ok)
	}
}

func TestPickBestRoute_SingleRoute(t *testing.T) {
	routes := mkRoutes(struct {
		id       string
		priority int
	}{"a", 0})
	got, ok := PickBestRoute(routes, &fakeHealth{})
	if !ok || got == nil || got.CredentialID != "a" {
		t.Fatalf("single route must be returned, got %+v ok=%v", got, ok)
	}
}

func TestPickBestRoute_LeastInflightWinsInSameTier(t *testing.T) {
	routes := mkRoutes(
		struct {
			id       string
			priority int
		}{"a", 0},
		struct {
			id       string
			priority int
		}{"b", 0},
		struct {
			id       string
			priority int
		}{"c", 0},
	)
	h := &fakeHealth{inflight: map[string]int64{"a": 10, "b": 2, "c": 7}}
	got, ok := PickBestRoute(routes, h)
	if !ok || got.CredentialID != "b" {
		t.Fatalf("least-inflight 'b' must win, got %v", got)
	}
}

func TestPickBestRoute_BlockedRoutesSkipped(t *testing.T) {
	routes := mkRoutes(
		struct {
			id       string
			priority int
		}{"a", 0}, // blocked
		struct {
			id       string
			priority int
		}{"b", 0}, // not blocked, inflight 5
		struct {
			id       string
			priority int
		}{"c", 0}, // not blocked, inflight 1 -> winner
	)
	h := &fakeHealth{
		blocked:  map[string]bool{"a": true},
		inflight: map[string]int64{"a": 0, "b": 5, "c": 1},
	}
	got, ok := PickBestRoute(routes, h)
	if !ok || got.CredentialID != "c" {
		t.Fatalf("blocked must skip, least-inflight non-blocked 'c' must win, got %v", got)
	}
}

func TestPickBestRoute_FallsThroughEntireBlockedTier(t *testing.T) {
	routes := mkRoutes(
		struct {
			id       string
			priority int
		}{"a", 0},
		struct {
			id       string
			priority int
		}{"b", 0},
		struct {
			id       string
			priority int
		}{"c", 1}, // tier 1 — fallback
	)
	h := &fakeHealth{
		blocked: map[string]bool{"a": true, "b": true},
	}
	got, ok := PickBestRoute(routes, h)
	if !ok || got.CredentialID != "c" {
		t.Fatalf("entire tier 0 blocked -> tier 1 wins, got %v", got)
	}
}

func TestPickBestRoute_AllBlockedReturnsFalse(t *testing.T) {
	routes := mkRoutes(
		struct {
			id       string
			priority int
		}{"a", 0},
		struct {
			id       string
			priority int
		}{"b", 1},
	)
	h := &fakeHealth{blocked: map[string]bool{"a": true, "b": true}}
	got, ok := PickBestRoute(routes, h)
	if ok || got != nil {
		t.Fatalf("all blocked must return (nil,false), got=%v ok=%v", got, ok)
	}
}

func TestWalkOrder_SortsByInflightThenTier(t *testing.T) {
	routes := mkRoutes(
		struct {
			id       string
			priority int
		}{"a", 0}, // inflight 7
		struct {
			id       string
			priority int
		}{"b", 0}, // inflight 1
		struct {
			id       string
			priority int
		}{"c", 0}, // inflight 3
		struct {
			id       string
			priority int
		}{"d", 1}, // inflight 0 — comes AFTER tier 0
	)
	h := &fakeHealth{
		inflight: map[string]int64{"a": 7, "b": 1, "c": 3, "d": 0},
	}
	order := WalkOrder(routes, h)
	if len(order) != 4 {
		t.Fatalf("expected 4 routes in walk, got %d", len(order))
	}
	want := []string{"b", "c", "a", "d"}
	for i, r := range order {
		if r.CredentialID != want[i] {
			t.Fatalf("walk order[%d] = %q want %q (full %v)", i, r.CredentialID, want[i], extractIDs(order))
		}
	}
}

func TestWalkOrder_DropsBlocked(t *testing.T) {
	routes := mkRoutes(
		struct {
			id       string
			priority int
		}{"a", 0},
		struct {
			id       string
			priority int
		}{"b", 0},
		struct {
			id       string
			priority int
		}{"c", 1},
	)
	h := &fakeHealth{blocked: map[string]bool{"a": true}}
	order := WalkOrder(routes, h)
	if len(order) != 2 {
		t.Fatalf("blocked must be dropped, expected 2 got %d", len(order))
	}
	if order[0].CredentialID != "b" || order[1].CredentialID != "c" {
		t.Fatalf("walk order wrong: %v", extractIDs(order))
	}
}

func extractIDs(rs []*credentials.Resolved) []string {
	out := make([]string, len(rs))
	for i, r := range rs {
		out[i] = r.CredentialID
	}
	return out
}

// Benchmark — must stay sub-microsecond for the hot path claim.
func BenchmarkPickBestRoute_20Routes(b *testing.B) {
	routes := make([]credentials.Resolved, 20)
	for i := range routes {
		routes[i] = credentials.Resolved{
			CredentialID: string(rune('a' + i)),
			Priority:     0,
		}
	}
	h := &fakeHealth{
		inflight: map[string]int64{},
		latency:  map[string]float64{},
	}
	for i := range routes {
		h.inflight[routes[i].CredentialID] = int64(i % 5)
		h.latency[routes[i].CredentialID] = float64(50 + (i*7)%200)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = PickBestRoute(routes, h)
	}
}

// TestPickBestRoute_LatencyBreaksTie verifies that when two routes have
// the same inflight count, the faster one (lower EWMA) wins.
func TestPickBestRoute_LatencyBreaksTie(t *testing.T) {
	routes := mkRoutes(
		struct {
			id       string
			priority int
		}{"slow", 0},
		struct {
			id       string
			priority int
		}{"fast", 0},
	)
	h := &fakeHealth{
		inflight: map[string]int64{"slow": 1, "fast": 1},
		latency:  map[string]float64{"slow": 800, "fast": 120},
	}
	got, ok := PickBestRoute(routes, h)
	if !ok || got.CredentialID != "fast" {
		t.Fatalf("equal load -> faster latency wins, got %+v", got)
	}
}

// TestPickBestRoute_HighLoadOverridesLatency verifies the scoring
// weighting: a heavily-loaded fast route loses to an idle slow one.
// score(2, 100) = 300 ; score(0, 250) = 250 → idle slow wins.
func TestPickBestRoute_HighLoadOverridesLatency(t *testing.T) {
	routes := mkRoutes(
		struct {
			id       string
			priority int
		}{"loaded_fast", 0},
		struct {
			id       string
			priority int
		}{"idle_slow", 0},
	)
	h := &fakeHealth{
		inflight: map[string]int64{"loaded_fast": 2, "idle_slow": 0},
		latency:  map[string]float64{"loaded_fast": 100, "idle_slow": 250},
	}
	got, ok := PickBestRoute(routes, h)
	if !ok || got.CredentialID != "idle_slow" {
		t.Fatalf("idle slow must win (score 250 vs 300), got %+v", got)
	}
}
