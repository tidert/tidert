package runtime_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/policy/approval"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

type realBusSessions struct {
	bus *sessionstore.Bus
}

func (r *realBusSessions) State(sid string) (*sessionstore.SessionState, error) {
	return r.bus.State(sid)
}
func (r *realBusSessions) AppendDurable(ctx context.Context, ev sessionstore.Event) (uint64, error) {
	return r.bus.AppendDurable(ctx, ev)
}
func (r *realBusSessions) Append(ctx context.Context, ev sessionstore.Event) (uint64, error) {
	return r.bus.Append(ctx, ev)
}

func buildE2EBus(t *testing.T) *sessionstore.Bus {
	t.Helper()
	paths := sessionstore.NewPaths(t.TempDir())
	flusher, err := sessionstore.NewDiskFlusher(sessionstore.DiskFlusherConfig{
		Paths:            paths,
		NumShards:        2,
		QueueCapPerShard: 4096,
		BatchMax:         100,
		FlushInterval:    2 * time.Millisecond,
		Fsync:            false,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := flusher.Start(); err != nil {
		t.Fatal(err)
	}
	bus, err := sessionstore.NewBus(sessionstore.BusConfig{
		Paths:               paths,
		Flusher:             flusher,
		EvictionInterval:    1 * time.Hour,
		StateIdleEvictAfter: 1 * time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := bus.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		bus.Stop(ctx)
		flusher.Stop(ctx)
	})
	return bus
}

func buildApprovalBotApp() *appmgr.RuntimeApp {
	return &appmgr.RuntimeApp{
		Meta: &appmgr.App{AppID: "approval-bot", Enabled: true},
		Definition: &schema.AppDefinition{
			SchemaVersion: 1,
			App: schema.AppMeta{
				AppID: "approval-bot", Name: "Approval Bot", Version: "1.0",
			},
			Agents: []schema.Agent{{
				ID:    "main",
				Role:  "assistant",
				Brain: schema.Brain{Provider: "openai", Model: "gpt-4o-mini"},
				SystemPrompt: "You can run Bash commands. Be concise. If a " +
					"command is approved and executes, summarise its " +
					"output in one sentence.",
			}},
			Tools: &schema.ToolsBlock{
				Capabilities: &schema.CapabilitiesConfig{
					DefaultPolicy: schema.CapAuto,
					MaxRiskLevel:  schema.RiskLevel(tool.RiskHigh),
					Approve: []schema.CapabilityGrant{{
						Module: "shell",
						Tools:  []string{"bash"},
						Reason: "Shell commands need explicit approval before running.",
					}},
					ApprovalTimeout: 60,
				},
			},
		},
		BundleDir: "/tmp/approval-bot",
	}
}

func TestSG5_E2E_ApprovalBotScenario(t *testing.T) {
	bus := buildE2EBus(t)
	sess := &realBusSessions{bus: bus}
	app := buildApprovalBotApp()
	apps := &stubApps{app: app}

	lc := &stubLLM{responses: []*llm.ChatResponse{
		{
			ToolCalls: []llm.ChatToolCall{{
				ID:   "tc-bash-1",
				Name: "shell.bash",
				Arguments: map[string]any{
					"command":     "echo \"hello world\"",
					"description": "Print hello world",
				},
			}},
		},
		{Content: "Printed hello world successfully."},
	}}

	disp := &captureDispatcher{
		outcome: runtime.ToolOutcome{
			Status: "completed",
			Parts: []sessionstore.MessagePart{
				{Type: sessionstore.PartTypeText, Text: "hello world\n"},
			},
		},
	}

	registry := approval.NewRegistry()
	e := newEngine(t, apps, sess, lc)
	e.Dispatcher = disp
	e.ApprovalRegistry = registry
	e.PolicyEvaluator = &runtime.DefaultPolicyEvaluator{
		Lookup: &staticLookup{m: map[string]*tool.Spec{
			"shell.bash": {Name: "bash", RiskLevel: tool.RiskHigh},
		}},
	}

	const sessID = "sess-e2e-approve"
	const userID = "e11e6e81e6864de9b654e02d309cc28a"
	if _, err := bus.AppendDurable(context.Background(), sessionstore.Event{
		Type:      sessionstore.EventSessionStarted,
		SessionID: sessID,
		AppID:     "approval-bot",
		UserID:    userID,
		Meta:      &sessionstore.MetaPayload{Title: "Demo"},
	}); err != nil {
		t.Fatalf("session init: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := e.Run(context.Background(), runtime.TurnInput{
			AppID: "approval-bot", SessionID: sessID, UserID: userID,
		})
		done <- err
	}()

	ap := waitForPendingApproval(t, bus, sessID, 2*time.Second)

	if ap.ID == "" {
		t.Errorf("request_id empty")
	}
	if ap.AgentID != "main" {
		t.Errorf("agent_id = %q, want main", ap.AgentID)
	}
	if ap.ToolName != "shell.bash" {
		t.Errorf("tool_name = %q, want shell.bash", ap.ToolName)
	}
	if got, _ := ap.ToolParams["command"].(string); got != "echo \"hello world\"" {
		t.Errorf("tool_params.command = %q, want 'echo \"hello world\"'", got)
	}
	if got, _ := ap.ToolParams["description"].(string); got != "Print hello world" {
		t.Errorf("tool_params.description = %q, want 'Print hello world'", got)
	}
	if ap.RiskLevel != "high" {
		t.Errorf("risk_level = %q, want high", ap.RiskLevel)
	}
	if ap.Reason != "Shell commands need explicit approval before running." {
		t.Errorf("reason = %q, want 'Shell commands need explicit approval before running.'", ap.Reason)
	}
	if ap.Status != "pending" {
		t.Errorf("status = %q, want pending", ap.Status)
	}

	if disp.count != 0 {
		t.Fatalf("PAUSE BROKEN : dispatcher called %d times before resolve", disp.count)
	}
	if lc.calls != 1 {
		t.Fatalf("EXTRA LLM CALL during pause : calls=%d, want 1", lc.calls)
	}

	deadline := time.Now().Add(time.Second)
	for registry.Pending() == 0 && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	if registry.Pending() == 0 {
		t.Fatal("registry never received a waiter")
	}
	if !registry.Resolve(ap.ID, approval.Resolution{
		Result: approval.ResultApproved,
		Reason: "user clicked approve",
	}) {
		t.Fatal("Resolve found no waiter")
	}

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("turn didn't complete after approve")
	}

	if disp.count != 1 {
		t.Fatalf("tool_calls_count = %d, want 1", disp.count)
	}

	state, _ := bus.State(sessID)
	state.RLock()

	var completed int
	for _, tc := range state.ToolCalls {
		if tc.Status == "completed" {
			completed++
		}
	}
	if completed != 1 {
		t.Errorf("completed tool_calls = %d, want 1", completed)
	}

	var lastAssistant string
	for _, m := range state.Messages {
		if m.Role == "assistant" && m.Content != "" {
			lastAssistant = m.Content
		}
	}
	state.RUnlock()

	if !strings.Contains(lastAssistant, "Printed") {
		t.Errorf("final agent reply = %q (want contains 'Printed')", lastAssistant)
	}

	state.RLock()
	finalAp := state.Approvals[ap.ID]
	state.RUnlock()
	if finalAp == nil {
		t.Fatal("approval state vanished")
	}

	t.Logf("✓ approval-bot scenario : 1 approval, 1 bash dispatch, 1 final reply")
}

func TestSG5_E2E_DenyScenario(t *testing.T) {
	bus := buildE2EBus(t)
	sess := &realBusSessions{bus: bus}
	apps := &stubApps{app: buildApprovalBotApp()}
	lc := &stubLLM{responses: []*llm.ChatResponse{
		{ToolCalls: []llm.ChatToolCall{{
			ID: "tc-bash-1", Name: "shell.bash",
			Arguments: map[string]any{"command": "rm -rf /"},
		}}},
		{Content: "Cannot proceed, the command was denied."},
	}}
	disp := &captureDispatcher{outcome: runtime.ToolOutcome{Status: "completed"}}
	registry := approval.NewRegistry()
	e := newEngine(t, apps, sess, lc)
	e.Dispatcher = disp
	e.ApprovalRegistry = registry
	e.PolicyEvaluator = &runtime.DefaultPolicyEvaluator{
		Lookup: &staticLookup{m: map[string]*tool.Spec{
			"shell.bash": {Name: "bash", RiskLevel: tool.RiskHigh},
		}},
	}

	const sessID = "sess-e2e-deny"
	const userID = "u-deny"
	_, _ = bus.AppendDurable(context.Background(), sessionstore.Event{
		Type: sessionstore.EventSessionStarted, SessionID: sessID,
		AppID: "approval-bot", UserID: userID,
	})

	done := make(chan error, 1)
	go func() {
		_, err := e.Run(context.Background(), runtime.TurnInput{
			AppID: "approval-bot", SessionID: sessID, UserID: userID,
		})
		done <- err
	}()

	ap := waitForPendingApproval(t, bus, sessID, 2*time.Second)

	deadline := time.Now().Add(time.Second)
	for registry.Pending() == 0 && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	registry.Resolve(ap.ID, approval.Resolution{
		Result: approval.ResultDenied,
		Reason: "too risky in this session",
	})

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("turn didn't complete after deny")
	}

	if disp.count != 0 {
		t.Fatalf("PROHIBITED DISPATCH : dispatcher called %d times despite deny", disp.count)
	}

	state, _ := bus.State(sessID)
	state.RLock()
	defer state.RUnlock()

	var errored int
	var lastErr string
	for _, tc := range state.ToolCalls {
		if tc.Status == "errored" {
			errored++
			lastErr = tc.Error
		}
	}
	if errored != 1 {
		t.Fatalf("errored tool_calls = %d, want 1", errored)
	}
	if !strings.Contains(lastErr, "too risky") {
		t.Errorf("error text missing reason : %q", lastErr)
	}
}

func TestSG5_E2E_ResolutionOrder_DenyOverApprove(t *testing.T) {
	bus := buildE2EBus(t)
	sess := &realBusSessions{bus: bus}
	app := buildApprovalBotApp()

	app.Definition.Tools.Capabilities.Deny = []schema.CapabilityGrant{{
		Module: "shell", Tools: []string{"bash"},
	}}
	apps := &stubApps{app: app}
	lc := &stubLLM{responses: []*llm.ChatResponse{
		{ToolCalls: []llm.ChatToolCall{{
			ID: "tc-1", Name: "shell.bash",
			Arguments: map[string]any{"command": "echo hi"},
		}}},
		{Content: "blocked"},
	}}
	disp := &captureDispatcher{}
	registry := approval.NewRegistry()
	e := newEngine(t, apps, sess, lc)
	e.Dispatcher = disp
	e.ApprovalRegistry = registry
	e.PolicyEvaluator = &runtime.DefaultPolicyEvaluator{
		Lookup: &staticLookup{m: map[string]*tool.Spec{
			"shell.bash": {Name: "bash", RiskLevel: tool.RiskHigh},
		}},
	}

	const sessID = "sess-deny-precedence"
	_, _ = bus.AppendDurable(context.Background(), sessionstore.Event{
		Type: sessionstore.EventSessionStarted, SessionID: sessID,
		AppID: "approval-bot", UserID: "u",
	})

	if _, err := e.Run(context.Background(), runtime.TurnInput{
		AppID: "approval-bot", SessionID: sessID, UserID: "u",
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if registry.Pending() != 0 {
		t.Fatalf("Pending approvals = %d, want 0 (deny must not pause)", registry.Pending())
	}

	if disp.count != 0 {
		t.Fatalf("PROHIBITED DISPATCH : %d", disp.count)
	}
}

func waitForPendingApproval(t *testing.T, bus *sessionstore.Bus, sid string, timeout time.Duration) *sessionstore.ApprovalState {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		state, err := bus.State(sid)
		if err == nil && state != nil {
			state.RLock()
			for _, ap := range state.Approvals {
				if ap.Status == "pending" {
					cp := *ap
					state.RUnlock()
					return &cp
				}
			}
			state.RUnlock()
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no pending approval within %v", timeout)
	return nil
}
