package runtime

import (
	"context"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime/turn"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/hooks"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

// Reproduces the h14 hook-stress finding: a tool_end hook conditioned on
// error_type (all_of(tool_failed, error_type: "timeout")) could never fire,
// because the tool_end Payload never set ErrorType at all - only the
// turn-level HookEventError did. A very natural pattern (notify only on
// timeouts, not every failure) was structurally dead. finishToolCall now
// mirrors ToolError into ErrorType so error_type conditions work on tool_end
// too.
func TestFinishToolCall_ErrorTypePopulatedForTimeoutMatch(t *testing.T) {
	sink := &capturingSink{}
	hookEngine := hooks.New([]schema.Hook{{
		ID: "h14-failed-timeout",
		On: schema.HookEventToolEnd,
		Condition: schema.HookCondition{
			Type: schema.CondAllOf,
			Params: map[string]any{
				"conditions": []any{
					map[string]any{"type": "tool_failed"},
					map[string]any{"type": "error_type", "match": "timeout"},
				},
			},
		},
		Action: schema.HookAction{
			Type:   schema.ActionLog,
			Params: map[string]any{"message": "tool timed out", "level": "warn"},
		},
	}}, hooks.ActionDeps{Sink: sink, Logger: nopActionLogger{}})

	e := &Engine{Sessions: sink, Hooks: staticHookSource{eng: hookEngine}}
	pool := turn.NewPool(turn.PoolConfig{})
	tr, err := turn.New(turn.Options{
		SessionID: "s1", AppID: "a1", Pool: pool, Sink: sink,
		IDGen: func() string { return "turn-1" },
	})
	if err != nil {
		t.Fatalf("turn.New: %v", err)
	}
	in := TurnInput{AppID: "a1", SessionID: "s1", UserID: "u1"}
	tc := llm.ChatToolCall{ID: "call-1", Name: "bash.run"}
	agent := &schema.Agent{ID: "main"}
	outcomes := []ToolOutcome{{
		Status: "errored",
		Error:  "tool \"bash.run\" exceeded the timeout per-call time limit and was cancelled",
	}}

	e.finishToolCall(context.Background(), in, tr, agent, tc, outcomes, 0, hooks.Payload{}, time.Now())

	deadline := time.Now().Add(2 * time.Second)
	var fired *sessionstore.HookPayload
	for time.Now().Before(deadline) {
		sink.mu.Lock()
		for _, ev := range sink.events {
			if ev.Type == sessionstore.EventHookFired && ev.Hook != nil && ev.Hook.HookID == "h14-failed-timeout" {
				fired = ev.Hook
			}
		}
		sink.mu.Unlock()
		if fired != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if fired == nil {
		t.Fatal("error_type condition never matched a timeout-flavored tool failure on tool_end")
	}
	if fired.Error != "" {
		t.Errorf("hook fired with error: %q", fired.Error)
	}
}

type nopActionLogger struct{}

func (nopActionLogger) Info(string, ...any)  {}
func (nopActionLogger) Warn(string, ...any)  {}
func (nopActionLogger) Error(string, ...any) {}
