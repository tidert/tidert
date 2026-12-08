package runtime_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/policy"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

type captureDispatcher struct {
	mu      sync.Mutex
	count   int
	outcome runtime.ToolOutcome
}

func (d *captureDispatcher) Dispatch(_ context.Context, _ runtime.ToolInvocation) runtime.ToolOutcome {
	d.mu.Lock()
	d.count++
	d.mu.Unlock()
	if d.outcome.Status == "" {
		return runtime.ToolOutcome{Status: "completed"}
	}
	return d.outcome
}

type staticLookup struct {
	m map[string]*tool.Spec
}

func (s *staticLookup) LookupToolSpec(_, _, module, action string) *tool.Spec {
	if s == nil {
		return nil
	}
	return s.m[module+"."+action]
}

func buildAppWithCaps(t *testing.T, caps *schema.CapabilitiesConfig) (*stubApps, *schema.Agent) {
	t.Helper()
	app := okAppBYOK(t, "", "", schema.Brain{Provider: "openai", Model: "gpt-4o-mini"}, false)
	if app.Definition.Tools == nil {
		app.Definition.Tools = &schema.ToolsBlock{}
	}
	if caps != nil {
		app.Definition.Tools.Capabilities = caps
	}

	app.Meta.Enabled = true
	return &stubApps{app: app}, &app.Definition.Agents[0]
}

func TestSG4_PolicyEvaluator_NilSkipsEnforcement(t *testing.T) {
	apps, _ := buildAppWithCaps(t, &schema.CapabilitiesConfig{
		Deny: []schema.CapabilityGrant{{Module: "filesystem"}},
	})
	sess := &stubSessions{state: okState(t), appendSeq: 1}
	lc := &stubLLM{responses: []*llm.ChatResponse{
		{ToolCalls: []llm.ChatToolCall{{ID: "c1", Name: "filesystem.read"}}},
		{Content: "done"},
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
		t.Fatalf("dispatcher count = %d, want 1 (nil PolicyEvaluator = no enforcement)", disp.count)
	}
}

func TestSG4_PolicyDeny_BlocksDispatch(t *testing.T) {
	apps, _ := buildAppWithCaps(t, &schema.CapabilitiesConfig{
		Deny: []schema.CapabilityGrant{{Module: "filesystem", Tools: []string{"delete"}}},
	})
	sess := &stubSessions{state: okState(t), appendSeq: 1}
	lc := &stubLLM{responses: []*llm.ChatResponse{
		{ToolCalls: []llm.ChatToolCall{{ID: "c1", Name: "filesystem.delete"}}},
		{Content: "couldnt"},
	}}
	disp := &captureDispatcher{}
	lookup := &staticLookup{m: map[string]*tool.Spec{
		"filesystem.delete": {Name: "delete", RiskLevel: tool.RiskLow},
	}}

	e := newEngine(t, apps, sess, lc)
	e.Dispatcher = disp
	e.PolicyEvaluator = &runtime.DefaultPolicyEvaluator{Lookup: lookup}

	if _, err := e.Run(context.Background(), runtime.TurnInput{
		AppID: "app-1", SessionID: "sess-1", UserID: "u",
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if disp.count != 0 {
		t.Fatalf("dispatcher count = %d, want 0 (deny must short-circuit)", disp.count)
	}

	ev := sess.findAppend("tool_result")
	if ev == nil || ev.Tool == nil {
		t.Fatal("no tool_result event")
	}
	if ev.Tool.Status != "errored" {
		t.Fatalf("status = %q, want errored", ev.Tool.Status)
	}
	if !strings.Contains(ev.Tool.Error, string(policy.GatePolicy)) {
		t.Errorf("error should mention gate code %q : %q", policy.GatePolicy, ev.Tool.Error)
	}
}

func TestSG4_PolicyApprove_BlocksDispatchUntilSG5(t *testing.T) {
	apps, _ := buildAppWithCaps(t, &schema.CapabilitiesConfig{
		Approve: []schema.CapabilityGrant{
			{Module: "shell", Tools: []string{"bash"},
				Reason: "shell needs explicit approval"},
		},
		MaxRiskLevel: schema.RiskLevel(tool.RiskHigh),
	})
	sess := &stubSessions{state: okState(t), appendSeq: 1}
	lc := &stubLLM{responses: []*llm.ChatResponse{
		{ToolCalls: []llm.ChatToolCall{{ID: "c1", Name: "shell.bash"}}},
		{Content: "fallback"},
	}}
	disp := &captureDispatcher{}
	lookup := &staticLookup{m: map[string]*tool.Spec{
		"shell.bash": {Name: "bash", RiskLevel: tool.RiskHigh},
	}}

	e := newEngine(t, apps, sess, lc)
	e.Dispatcher = disp
	e.PolicyEvaluator = &runtime.DefaultPolicyEvaluator{Lookup: lookup}

	if _, err := e.Run(context.Background(), runtime.TurnInput{
		AppID: "app-1", SessionID: "sess-1", UserID: "u",
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if disp.count != 0 {
		t.Fatalf("dispatcher count = %d, want 0 (approve must short-circuit)", disp.count)
	}
	ev := sess.findAppend("tool_result")
	if ev == nil || ev.Tool == nil {
		t.Fatal("no tool_result event")
	}
	if ev.Tool.Status != "errored" {
		t.Fatalf("status = %q, want errored", ev.Tool.Status)
	}
	if !strings.Contains(ev.Tool.Error, "approval") {
		t.Errorf("error should mention approval : %q", ev.Tool.Error)
	}
}

func TestSG4_PolicyAllow_PassesToDispatch(t *testing.T) {
	apps, _ := buildAppWithCaps(t, &schema.CapabilitiesConfig{
		DefaultPolicy: schema.CapAuto,
	})
	sess := &stubSessions{state: okState(t), appendSeq: 1}
	lc := &stubLLM{responses: []*llm.ChatResponse{
		{ToolCalls: []llm.ChatToolCall{{ID: "c1", Name: "filesystem.read"}}},
		{Content: "done"},
	}}
	disp := &captureDispatcher{}
	lookup := &staticLookup{m: map[string]*tool.Spec{
		"filesystem.read": {Name: "read", RiskLevel: tool.RiskLow},
	}}

	e := newEngine(t, apps, sess, lc)
	e.Dispatcher = disp
	e.PolicyEvaluator = &runtime.DefaultPolicyEvaluator{Lookup: lookup}

	if _, err := e.Run(context.Background(), runtime.TurnInput{
		AppID: "app-1", SessionID: "sess-1", UserID: "u",
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if disp.count != 1 {
		t.Fatalf("dispatcher count = %d, want 1 (allow must reach dispatcher)", disp.count)
	}
}

func TestSG4_SystemModuleBypassesPolicy(t *testing.T) {
	apps, _ := buildAppWithCaps(t, &schema.CapabilitiesConfig{
		DefaultPolicy: schema.CapBlock,
		Deny:          []schema.CapabilityGrant{{Module: "context_builder"}},
	})
	sess := &stubSessions{state: okState(t), appendSeq: 1}
	lc := &stubLLM{responses: []*llm.ChatResponse{
		{ToolCalls: []llm.ChatToolCall{{ID: "c1", Name: "context_builder.list"}}},
		{Content: "done"},
	}}
	disp := &captureDispatcher{}
	e := newEngine(t, apps, sess, lc)
	e.Dispatcher = disp
	e.PolicyEvaluator = &runtime.DefaultPolicyEvaluator{
		Lookup: &staticLookup{},
	}

	if _, err := e.Run(context.Background(), runtime.TurnInput{
		AppID: "app-1", SessionID: "sess-1", UserID: "u",
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if disp.count != 1 {
		t.Fatalf("dispatcher count = %d, want 1 (system module bypass)", disp.count)
	}
}

func TestSG4_MetaToolBypassesPolicy(t *testing.T) {
	apps, _ := buildAppWithCaps(t, &schema.CapabilitiesConfig{
		DefaultPolicy: schema.CapBlock,
	})
	sess := &stubSessions{state: okState(t), appendSeq: 1}
	lc := &stubLLM{responses: []*llm.ChatResponse{
		{ToolCalls: []llm.ChatToolCall{{ID: "c1", Name: "execute_tool"}}},
		{Content: "done"},
	}}
	disp := &captureDispatcher{}
	e := newEngine(t, apps, sess, lc)
	e.Dispatcher = disp
	e.PolicyEvaluator = &runtime.DefaultPolicyEvaluator{Lookup: &staticLookup{}}

	if _, err := e.Run(context.Background(), runtime.TurnInput{
		AppID: "app-1", SessionID: "sess-1", UserID: "u",
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if disp.count != 1 {
		t.Fatalf("dispatcher count = %d, want 1 (meta-tool bypass)", disp.count)
	}
}

func TestSG4_InactiveApp_BlocksAllCalls(t *testing.T) {
	apps, _ := buildAppWithCaps(t, &schema.CapabilitiesConfig{DefaultPolicy: schema.CapAuto})
	apps.app.Meta.Enabled = false
	sess := &stubSessions{state: okState(t), appendSeq: 1}
	lc := &stubLLM{responses: []*llm.ChatResponse{
		{ToolCalls: []llm.ChatToolCall{{ID: "c1", Name: "filesystem.read"}}},
		{Content: "couldnt"},
	}}
	disp := &captureDispatcher{}
	e := newEngine(t, apps, sess, lc)
	e.Dispatcher = disp
	e.PolicyEvaluator = &runtime.DefaultPolicyEvaluator{
		Lookup: &staticLookup{m: map[string]*tool.Spec{
			"filesystem.read": {Name: "read", RiskLevel: tool.RiskLow},
		}},
	}

	if _, err := e.Run(context.Background(), runtime.TurnInput{
		AppID: "app-1", SessionID: "sess-1", UserID: "u",
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if disp.count != 0 {
		t.Fatalf("dispatcher count = %d, want 0 (inactive app)", disp.count)
	}
	ev := sess.findAppend("tool_result")
	if ev == nil || ev.Tool == nil || ev.Tool.Status != "errored" {
		t.Fatalf("expected errored tool_result, got %+v", ev)
	}
	if !strings.Contains(ev.Tool.Error, string(policy.GateInactive)) {
		t.Errorf("error should mention %q : %q", policy.GateInactive, ev.Tool.Error)
	}
}

func TestSG4_RiskOverCeiling_BlocksDispatch(t *testing.T) {
	apps, _ := buildAppWithCaps(t, &schema.CapabilitiesConfig{
		DefaultPolicy: schema.CapAuto,
		MaxRiskLevel:  schema.RiskLevel(tool.RiskMedium),
	})
	sess := &stubSessions{state: okState(t), appendSeq: 1}
	lc := &stubLLM{responses: []*llm.ChatResponse{
		{ToolCalls: []llm.ChatToolCall{{ID: "c1", Name: "shell.bash"}}},
		{Content: "couldnt"},
	}}
	disp := &captureDispatcher{}
	e := newEngine(t, apps, sess, lc)
	e.Dispatcher = disp
	e.PolicyEvaluator = &runtime.DefaultPolicyEvaluator{
		Lookup: &staticLookup{m: map[string]*tool.Spec{
			"shell.bash": {Name: "bash", RiskLevel: tool.RiskHigh},
		}},
	}

	if _, err := e.Run(context.Background(), runtime.TurnInput{
		AppID: "app-1", SessionID: "sess-1", UserID: "u",
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if disp.count != 0 {
		t.Fatalf("dispatcher count = %d, want 0 (gate 2)", disp.count)
	}
	ev := sess.findAppend("tool_result")
	if !strings.Contains(ev.Tool.Error, string(policy.GateRisk)) {
		t.Errorf("error should mention gate %q : %q", policy.GateRisk, ev.Tool.Error)
	}
}
