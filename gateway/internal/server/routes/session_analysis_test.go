package routes

import (
	"testing"
	"time"
)

func ev(role, trace string, at time.Time, in, cache, out int64, cost float64) usageDetailEvent {
	e := usageDetailEvent{ts: at, model: "anthropic/claude-sonnet-5.5", promptTok: in, cacheRead: cache, complTok: out, cost: cost, latency: 1000}
	if role != "" {
		e.agentRole = &role
	}
	if trace != "" {
		e.traceID = &trace
	}
	return e
}

func TestAnalyzeSession_BackgroundSummariesThatNeverRanAreNamedAsTheCostDriver(t *testing.T) {
	t0 := time.Date(2026, 12, 12, 15, 0, 0, 0, time.UTC)
	var events []usageDetailEvent
	for i := 0; i < 4; i++ {
		trace := string(rune('a'+i)) + "000000000000000000000000000000f"
		at := t0.Add(time.Duration(i) * time.Minute)
		events = append(events,
			ev("worker", trace, at.Add(5*time.Second), 60000, 50000, 500, 0.06),
			ev("worker", trace, at.Add(15*time.Second), 70000, 60000, 400, 0.05),
			ev("compaction", "", at.Add(25*time.Second), 20000, 300, 5000, 0.12))
	}
	a := analyzeSession(events, 256000)
	if a.Window != 256000 || a.PeakPromptTokens != 70000 || len(a.Turns) != 4 {
		t.Fatalf("%+v", a)
	}
	if a.Turns[0].Calls != 2 || a.Turns[0].BackgroundCalls != 1 || a.Turns[0].BackgroundCostUSD != 0.12 {
		t.Fatalf("the summary after a message belongs to that message: %+v", a.Turns[0])
	}
	if a.ByRole[0].Role != "compaction" || !a.ByRole[0].Background {
		t.Fatalf("roles by cost: %+v", a.ByRole)
	}
	kinds := map[string]sessionSignal{}
	for _, s := range a.Signals {
		kinds[s.Kind] = s
	}
	bg, ok := kinds["background_cost"]
	if !ok || bg.Values["calls"] != 4 {
		t.Fatalf("background cost not named: %+v", a.Signals)
	}
	if share := bg.Values["share"].(float64); share < 0.5 || share > 0.53 {
		t.Fatalf("share %v", share)
	}
	for _, k := range []string{"background_cache_low", "background_output_heavy", "heaviest_turn", "cache_working"} {
		if _, ok := kinds[k]; !ok {
			t.Errorf("missing signal %s in %+v", k, a.Signals)
		}
	}
	if _, ok := kinds["context_near_window"]; ok {
		t.Error("a context at 27% of the window was called near the window")
	}
}

func TestAnalyzeSession_ASessionWithoutTracesStillGetsItsCostDrivers(t *testing.T) {
	t0 := time.Now()
	events := []usageDetailEvent{
		ev("", "", t0, 240000, 1000, 300, 0.7),
		ev("", "", t0.Add(time.Second), 245000, 2000, 300, 0.7),
		ev("", "", t0.Add(2*time.Second), 250000, 1000, 300, 0.7),
	}
	a := analyzeSession(events, 256000)
	kinds := map[string]bool{}
	for _, s := range a.Signals {
		kinds[s.Kind] = true
	}
	if len(a.Turns) != 0 || !kinds["context_near_window"] || !kinds["cache_low"] || kinds["background_cost"] {
		t.Fatalf("%+v", a)
	}
}
