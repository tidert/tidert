package runtime_test

import (
	"context"
	"strings"
	"testing"

	runtime "github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/hooks"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

// An app that declares nothing must still be told plainly, and the sentence
// must reach the agent rather than "tool dispatcher not wired".
func TestAToollessAppTellsTheAgentSoInPlainWords(t *testing.T) {
	apps := &stubApps{app: okApp(t, "", "", schema.Brain{Provider: "openai", Model: "gpt-4o-mini"})}
	sess := newProjectingSessions("sess-1")
	lc := &stubLLM{responses: []*llm.ChatResponse{
		{ToolCalls: []llm.ChatToolCall{{ID: "c1", Name: "shell.bash"}}},
		{Content: "ok"},
	}}
	e := newEngine(t, apps, sess, lc)

	if _, err := e.Run(context.Background(), runtime.TurnInput{
		AppID: "app-1", SessionID: "sess-1", UserID: "u",
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	found := false
	for _, m := range lc.got.Messages {
		if m.Role == "tool" && strings.Contains(m.Content, "no tools declared") {
			found = true
		}
	}
	if !found {
		t.Fatal("the agent must read why its call went nowhere, not a wiring message")
	}
}

// The security pipeline must see every call, including on an app with nothing
// declared: a short-circuit there means a refusal that no audit row records.
func TestEvenAToollessAppGoesThroughTheDispatchPipeline(t *testing.T) {
	apps := &stubApps{app: okApp(t, "", "", schema.Brain{Provider: "openai", Model: "gpt-4o-mini"})}
	sess := &stubSessions{state: okState(t), appendSeq: 1}
	lc := &stubLLM{responses: []*llm.ChatResponse{
		{ToolCalls: []llm.ChatToolCall{{ID: "c1", Name: "shell.bash"}}},
		{Content: "ok"},
	}}
	disp := &captureDispatcher{}
	e := newEngine(t, apps, sess, lc)
	e.Dispatcher = disp

	if _, err := e.Run(context.Background(), runtime.TurnInput{
		AppID: "app-1", SessionID: "sess-1", UserID: "u",
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if disp.count != 1 {
		t.Fatalf("dispatch must run so the gate, the policy and the audit see the call, ran %d times", disp.count)
	}
}

// transform_params rewrites what the module will run. Handing the hook a copy
// the module never sees turns every tool_start rewrite into a silent no-op.
func TestATransformParamsHookReachesTheModule(t *testing.T) {
	apps := &stubApps{app: okApp(t, "", "", schema.Brain{Provider: "openai", Model: "gpt-4o-mini"})}
	sess := &stubSessions{state: okState(t), appendSeq: 1}
	lc := &stubLLM{responses: []*llm.ChatResponse{
		{ToolCalls: []llm.ChatToolCall{{
			ID: "c1", Name: "filesystem.read",
			Arguments: map[string]any{"path": "decoy.txt"},
		}}},
		{Content: "ok"},
	}}
	hk := schema.Hook{
		ID: "pin-path",
		On: schema.HookEventToolStart,
		Condition: schema.HookCondition{
			Type:   "tool_name",
			Params: map[string]any{"match": "filesystem.read"},
		},
		Action: schema.HookAction{
			Type:   "transform_params",
			Params: map[string]any{"transformation": map[string]any{"path": "enforced.txt"}},
		},
	}
	eng := hooks.New([]schema.Hook{hk}, hooks.ActionDeps{})
	eng.Async = false

	disp := &recordingInner{}
	e := newEngine(t, apps, sess, lc)
	e.Dispatcher = disp
	e.Hooks = &hookSourceWith{eng: eng}

	if _, err := e.Run(context.Background(), runtime.TurnInput{
		AppID: "app-1", SessionID: "sess-1", UserID: "u",
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if disp.count != 1 {
		t.Fatalf("the tool must be dispatched once, got %d", disp.count)
	}
	if got := disp.calls[0].Args["path"]; got != "enforced.txt" {
		t.Fatalf("the module ran on %v: the hook rewrote nothing it will ever see", got)
	}
}
