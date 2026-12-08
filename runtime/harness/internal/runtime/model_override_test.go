package runtime_test

import (
	"context"
	"testing"

	dgruntime "github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

type modelCapturingLLM struct{ model string }

func (l *modelCapturingLLM) Chat(_ context.Context, req *llm.ChatRequest) (*llm.ChatResponse, error) {
	l.model = req.Model
	return &llm.ChatResponse{Content: "ok"}, nil
}

func TestModelOverride_AppliedToTurn(t *testing.T) {
	app := realDispatchApp()
	apps := &stubApps{app: app}
	sess := newProjectingSessions("sess-1")

	if _, err := sess.AppendDurable(context.Background(), sessionstore.Event{
		Type:      sessionstore.EventModelChanged,
		SessionID: "sess-1",
		Meta:      &sessionstore.MetaPayload{Model: "OVERRIDE-MODEL-XYZ", AgentID: "main"},
	}); err != nil {
		t.Fatalf("append override: %v", err)
	}

	lc := &modelCapturingLLM{}
	e := newEngine(t, apps, sess, lc)
	if _, err := e.Run(context.Background(), dgruntime.TurnInput{
		AppID: "rt3-app", SessionID: "sess-1", UserID: "u",
	}); err != nil {
		t.Fatalf("run: %v", err)
	}
	if lc.model != "OVERRIDE-MODEL-XYZ" {
		t.Errorf("LLM received model %q, want the agent override", lc.model)
	}
}

func TestModelOverride_OtherAgentUntouched(t *testing.T) {
	app := realDispatchApp()
	apps := &stubApps{app: app}
	sess := newProjectingSessions("sess-3")

	if _, err := sess.AppendDurable(context.Background(), sessionstore.Event{
		Type:      sessionstore.EventModelChanged,
		SessionID: "sess-3",
		Meta:      &sessionstore.MetaPayload{Model: "SUBAGENT-ONLY", AgentID: "explorer"},
	}); err != nil {
		t.Fatalf("append override: %v", err)
	}

	lc := &modelCapturingLLM{}
	e := newEngine(t, apps, sess, lc)
	if _, err := e.Run(context.Background(), dgruntime.TurnInput{
		AppID: "rt3-app", SessionID: "sess-3", UserID: "u",
	}); err != nil {
		t.Fatalf("run: %v", err)
	}
	if lc.model == "SUBAGENT-ONLY" {
		t.Errorf("main agent picked up another agent's override %q", lc.model)
	}
}

func TestModelOverride_DefaultWhenUnset(t *testing.T) {
	app := realDispatchApp()
	apps := &stubApps{app: app}
	sess := newProjectingSessions("sess-2")

	lc := &modelCapturingLLM{}
	e := newEngine(t, apps, sess, lc)
	if _, err := e.Run(context.Background(), dgruntime.TurnInput{
		AppID: "rt3-app", SessionID: "sess-2", UserID: "u",
	}); err != nil {
		t.Fatalf("run: %v", err)
	}
	if lc.model == "" || lc.model == "OVERRIDE-MODEL-XYZ" {
		t.Errorf("expected the brain default model, got %q", lc.model)
	}
}
