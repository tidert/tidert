package runtime_test

import (
	"context"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/hooks"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

func TestCTX7_AnchorDrivesCompactionViaRealEngine(t *testing.T) {
	app := realDispatchApp()
	app.Definition.Agents[0].Brain.Context = &schema.ContextConfig{MaxTokens: 1000}
	apps := &stubApps{app: app}
	sess := newProjectingSessions("sess-ctx7")
	ctx := context.Background()

	lc := &stubLLM{resp: &llm.ChatResponse{
		Content: "done",
		Usage:   llm.Usage{PromptTokens: 900, CompletionTokens: 50},
	}}
	comp := &truncatingCompactor{sess: sess}
	e := newEngine(t, apps, sess, lc)
	e.Hooks = &hookSourceWith{eng: hooks.New(
		[]schema.Hook{autoCompactHook(0.5)},
		hooks.ActionDeps{Logger: silentRT4Logger{}, Compactor: comp},
	)}

	appendUserMsg(t, sess, "sess-ctx7", "MSG-1")
	if _, err := e.Run(ctx, runtime.TurnInput{AppID: "rt3-app", SessionID: "sess-ctx7", UserID: "u"}); err != nil {
		t.Fatalf("turn 1: %v", err)
	}
	if comp.timesCalled() != 0 {
		t.Fatalf("turn 1 must not compact (gauge was 0 at its turn_start), called=%d", comp.timesCalled())
	}

	if got := sess.count(sessionstore.EventTokenUsage); got != 1 {
		t.Fatalf("engine must persist exactly one token_usage anchor per turn, got %d", got)
	}
	if g := mustState(t, sess, "sess-ctx7").ContextTokens; g != 950 {
		t.Fatalf("occupancy gauge = %d, want 950 (prompt 900 + completion 50, last-wins)", g)
	}

	appendUserMsg(t, sess, "sess-ctx7", "MSG-2")
	appendUserMsg(t, sess, "sess-ctx7", "MSG-3")
	if _, err := e.Run(ctx, runtime.TurnInput{AppID: "rt3-app", SessionID: "sess-ctx7", UserID: "u"}); err != nil {
		t.Fatalf("turn 2: %v", err)
	}
	if comp.timesCalled() < 1 {
		t.Fatal("auto_compact did NOT fire on turn 2 despite the engine-anchored gauge crossing the threshold — the prod path is still broken")
	}
	full := mustState(t, sess, "sess-ctx7")
	if full.ContextCompaction == nil || full.ContextCompaction.CutoffSeq == 0 {
		t.Fatalf("no real compaction marker after turn 2: %+v", full.ContextCompaction)
	}
	t.Logf("PROVEN: engine emitted usage anchor (gauge=950) → turn-2 pressure 0.95>0.5 → real compaction (cutoffSeq=%d), zero manual seeding", full.ContextCompaction.CutoffSeq)
}

func TestCTX7_GaugeIsOccupancyNotCumulativeCost(t *testing.T) {
	s := sessionstore.NewSessionState("s1")

	sessionstore.Apply(s, &sessionstore.Event{
		Seq: 1, Type: sessionstore.EventTokenUsage, SessionID: "s1",
		Cost: &sessionstore.CostPayload{TokensIn: 300, TokensOut: 100},
	})
	sessionstore.Apply(s, &sessionstore.Event{
		Seq: 2, Type: sessionstore.EventTokenUsage, SessionID: "s1",
		Cost: &sessionstore.CostPayload{TokensIn: 500, TokensOut: 120},
	})

	if s.ContextTokens != 620 {
		t.Errorf("occupancy gauge = %d, want 620 (last-wins, not summed)", s.ContextTokens)
	}

	if s.TokensIn != 800 || s.TokensOut != 220 {
		t.Errorf("cost counters = in:%d out:%d, want in:800 out:220 (cumulative)", s.TokensIn, s.TokensOut)
	}
}
