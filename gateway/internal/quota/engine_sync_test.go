package quota

import (
	"context"
	"testing"
	"time"
)

// syncTestEngine builds an Engine whose registry cache is pre-seeded (no DB):
// plans marked fresh, user "u1" resolving to the given plan definition.
func syncTestEngine(def *Definition) *Engine {
	reg := NewRegistry(nil, time.Hour, time.Hour)
	reg.plansLoaded = time.Now()
	seedUser(reg, "u1", "test", def)
	return NewEngine(nil, reg)
}

// The pre-dispatch gate must refuse an at-limit user IMMEDIATELY — no
// supervisor tick involved (none runs in this test).
func TestCheckBlockSync_BlocksAtLimitWithoutSupervisor(t *testing.T) {
	e := syncTestEngine(&Definition{
		TokensTotal: &Metric{PerDay: &Rule{Limit: 100}},
	})
	e.Record("u1", []Increment{{Metric: "tokens_total", Delta: 100}})

	block := e.CheckBlockSync(context.Background(), "u1")
	if block == nil {
		t.Fatal("expected an immediate block at limit, got nil")
	}
	if block.Metric != "tokens_total" || block.Window != "per_day" {
		t.Fatalf("unexpected block %+v", block)
	}
	// The block must now also be sticky (fast path on the next request).
	if e.CheckBlock("u1") == nil {
		t.Fatal("expected the sync evaluation to persist a sticky block")
	}
}

func TestCheckBlockSync_UnderLimitPasses(t *testing.T) {
	e := syncTestEngine(&Definition{
		TokensTotal: &Metric{PerDay: &Rule{Limit: 100}},
	})
	e.Record("u1", []Increment{{Metric: "tokens_total", Delta: 99}})

	if block := e.CheckBlockSync(context.Background(), "u1"); block != nil {
		t.Fatalf("expected pass under limit, got block %+v", block)
	}
}

// audio_seconds is a displayed plan metric — it must be enforced too.
func TestCheckBlockSync_AudioSecondsEnforced(t *testing.T) {
	e := syncTestEngine(&Definition{
		AudioSeconds: &Metric{PerDay: &Rule{Limit: 60}},
	})
	e.Record("u1", []Increment{{Metric: "audio_seconds", Delta: 61}})

	block := e.CheckBlockSync(context.Background(), "u1")
	if block == nil {
		t.Fatal("expected audio_seconds to be an enforced metric")
	}
	if block.Metric != "audio_seconds" {
		t.Fatalf("unexpected metric %q", block.Metric)
	}
}

// Restart amnesia: counters exist (as after Boot) but no sticky block was
// ever written — the first synchronous check must still block.
func TestCheckBlockSync_HealsRestartAmnesia(t *testing.T) {
	e := syncTestEngine(&Definition{
		Requests: &Metric{PerMonth: &Rule{Limit: 10}},
	})
	// Simulate Boot-restored counters: bucket present, blocks map empty.
	now := time.Now().UTC()
	key := BucketKey("requests", "per_month", now)
	start, end := windowBucket(now, "per_month")
	e.shard("u1").counters["u1"] = map[string]*Bucket{key: {
		Metric: "requests", Window: "per_month", WindowKey: key,
		BucketStart: start, BucketEnd: end, Value: 10,
	}}

	if block := e.CheckBlockSync(context.Background(), "u1"); block == nil {
		t.Fatal("expected restored counters to block on first request")
	}
}

// ── Hot-path latency proof ────────────────────────────────────────────────

// Steady state: registry cache warm, user under limit → the exact work
// CheckBlockSync adds to every gated request.
func BenchmarkCheckBlockSync_WarmUnderLimit(b *testing.B) {
	e := syncTestEngine(&Definition{
		TokensTotal: &Metric{PerDay: &Rule{Limit: 1e12}},
		Requests:    &Metric{PerMinute: &Rule{Limit: 1e12}},
		CostUSD:     &Metric{PerMonth: &Rule{Limit: 1e12}},
	})
	// Realistic counter population: all enforced metrics, all windows.
	e.Record("u1", []Increment{
		{Metric: "tokens_total", Delta: 1000},
		{Metric: "tokens_input", Delta: 800},
		{Metric: "tokens_output", Delta: 200},
		{Metric: "requests", Delta: 1},
		{Metric: "messages", Delta: 1},
		{Metric: "cost_usd", Delta: 0.01},
	})
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if e.CheckBlockSync(ctx, "u1") != nil {
			b.Fatal("unexpected block")
		}
	}
}

// Blocked user: sticky-block fast path (map lookup only).
func BenchmarkCheckBlockSync_Blocked(b *testing.B) {
	e := syncTestEngine(&Definition{
		TokensTotal: &Metric{PerDay: &Rule{Limit: 10}},
	})
	e.Record("u1", []Increment{{Metric: "tokens_total", Delta: 10}})
	ctx := context.Background()
	if e.CheckBlockSync(ctx, "u1") == nil {
		b.Fatal("expected block")
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if e.CheckBlockSync(ctx, "u1") == nil {
			b.Fatal("expected block")
		}
	}
}
