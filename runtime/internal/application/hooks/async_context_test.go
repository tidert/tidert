package hooks_test

import (
	"context"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/hooks"
)

type toolCallerFunc func(ctx context.Context, name string, args map[string]any) (string, error)

func (f toolCallerFunc) Call(ctx context.Context, name string, args map[string]any) (string, error) {
	return f(ctx, name, args)
}

// Reproduces the exact production bug: session_runner.runOnce cancels the
// turn's context the instant Engine.Run returns, without waiting for
// fire-and-forget async hook actions. Before the fix, an async action slower
// than that tiny window died with "context canceled" on every real run - the
// h20 hook-stress live test caught this once the .frc param-loss bug (a
// separate issue) stopped masking it. Deps.Caller here simulates a slow
// module action (like a real web.search call) racing the parent cancel.
func TestFire_AsyncActionSurvivesParentCancelAfterFireReturns(t *testing.T) {
	parent, cancel := context.WithCancel(context.Background())

	done := make(chan error, 1)
	realCaller := toolCallerFunc(func(ctx context.Context, name string, args map[string]any) (string, error) {
		select {
		case <-time.After(150 * time.Millisecond):
			done <- ctx.Err()
			return "ok", nil
		case <-ctx.Done():
			done <- ctx.Err()
			return "", ctx.Err()
		}
	})

	eng := hooks.New([]schema.Hook{{
		ID:        "async-outlives-turn",
		On:        schema.HookEventTurnEnd,
		Condition: schema.HookCondition{Type: schema.CondAlways},
		Action: schema.HookAction{
			Type:   schema.ActionModuleAction,
			Params: map[string]any{"action": "web.search", "query": "fluxrt status"},
		},
	}}, hooks.ActionDeps{Caller: realCaller})

	eng.Fire(parent, schema.HookEventTurnEnd, nil, hooks.Payload{SessionID: "s1", AppID: "hook-stress-h20"})

	// Mirrors session_runner.runOnce's `defer abort(nil)`: cancel the parent
	// the instant Fire() returns, before the async goroutine has finished.
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("async hook action was canceled by the turn's own context teardown: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("async hook action never ran")
	}
}
