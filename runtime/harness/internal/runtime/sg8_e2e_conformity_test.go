package runtime_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/policy"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

type policyAwareCatalog struct {
	universe []policy.AvailableAction
	app      *appmgr.RuntimeApp
}

func (c *policyAwareCatalog) ToolsForAgent(agent *schema.Agent) []llm.ToolSpec {
	if c.app == nil || c.app.Definition == nil || c.app.Definition.Tools == nil {
		return nil
	}
	caps := c.app.Definition.Tools.Capabilities
	active := c.app.Meta != nil && c.app.Meta.Enabled
	visible := policy.BuildAgentToolset(active, caps, agent, c.universe)
	out := make([]llm.ToolSpec, len(visible))
	for i, a := range visible {
		out[i] = llm.ToolSpec{
			Name:        a.Module + "." + a.Action,
			Description: a.Module + " " + a.Action,
		}
	}
	return out
}

func catalogTool(module, action string, risk tool.RiskLevel) policy.AvailableAction {
	return policy.AvailableAction{
		Module: module, Action: action,
		Spec: &tool.Spec{
			Name:      module + "." + action,
			RiskLevel: risk,
		},
	}
}

func runSG8Scenario(
	t *testing.T,
	app *appmgr.RuntimeApp,
	universe []policy.AvailableAction,
) ([]string, *stubLLM) {
	t.Helper()
	apps := &stubApps{app: app}
	sess := &stubSessions{state: okState(t), appendSeq: 1}
	lc := &stubLLM{responses: []*llm.ChatResponse{
		{Content: "OK (no tools needed for this assertion)"},
	}}
	cat := &policyAwareCatalog{universe: universe, app: app}

	e := newEngine(t, apps, sess, lc)
	e.Tools = cat

	if _, err := e.Run(context.Background(), runtime.TurnInput{
		AppID: "approval-bot", SessionID: "sess-1", UserID: "u",
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if lc.got == nil {
		t.Fatal("no ChatRequest captured")
	}
	names := make([]string, len(lc.got.Tools))
	for i, t := range lc.got.Tools {
		names[i] = t.Name
	}
	return names, lc
}

func hasName(slice []string, name string) bool {
	for _, n := range slice {
		if n == name {
			return true
		}
	}
	return false
}

func TestSG8_GatesBot_ReproducesDocTranscript(t *testing.T) {
	app := &appmgr.RuntimeApp{
		Meta: &appmgr.App{AppID: "gates-bot", Enabled: true},
		Definition: &schema.AppDefinition{
			Agents: []schema.Agent{{
				ID: "main", Role: "assistant",
				Brain: schema.Brain{Provider: "openai", Model: "gpt-4o-mini"},
			}},
			Tools: &schema.ToolsBlock{
				Capabilities: &schema.CapabilitiesConfig{
					DefaultPolicy: schema.CapAuto,
					MaxRiskLevel:  schema.RiskLevel(tool.RiskMedium),
					Grant: []schema.CapabilityGrant{
						{Module: "filesystem", Tools: []string{"read", "glob", "grep"}},
					},
				},
			},
		},
	}
	universe := []policy.AvailableAction{
		catalogTool("shell", "bash", tool.RiskHigh),
		catalogTool("filesystem", "read", tool.RiskLow),
		catalogTool("filesystem", "write", tool.RiskMedium),
		catalogTool("filesystem", "edit", tool.RiskMedium),
		catalogTool("filesystem", "glob", tool.RiskLow),
		catalogTool("filesystem", "grep", tool.RiskLow),
	}

	names, _ := runSG8Scenario(t, app, universe)

	if hasName(names, "shell.bash") {
		t.Fatalf("shell.bash visible to LLM (doc says it must NOT be)\nfull list: %v", names)
	}

	for _, want := range []string{
		"filesystem.read", "filesystem.glob", "filesystem.grep",
	} {
		if !hasName(names, want) {
			t.Errorf("%s missing from LLM tool list (doc says it must be visible)\nfull list: %v", want, names)
		}
	}
}

func TestSG8_HiddenBot_ReproducesDocBehaviour(t *testing.T) {
	app := &appmgr.RuntimeApp{
		Meta: &appmgr.App{AppID: "hidden-bot", Enabled: true},
		Definition: &schema.AppDefinition{
			Agents: []schema.Agent{{
				ID: "main", Role: "assistant",
				Brain: schema.Brain{Provider: "openai", Model: "gpt-4o-mini"},
			}},
			Tools: &schema.ToolsBlock{
				Capabilities: &schema.CapabilitiesConfig{
					DefaultPolicy: schema.CapAuto,
					HiddenActions: []schema.CapabilityGrant{
						{Module: "filesystem", Tools: []string{"glob"}},
					},
				},
			},
		},
	}
	universe := []policy.AvailableAction{
		catalogTool("filesystem", "read", tool.RiskLow),
		catalogTool("filesystem", "write", tool.RiskMedium),
		catalogTool("filesystem", "edit", tool.RiskMedium),
		catalogTool("filesystem", "glob", tool.RiskLow),
		catalogTool("filesystem", "grep", tool.RiskLow),
	}

	names, _ := runSG8Scenario(t, app, universe)

	if hasName(names, "filesystem.glob") {
		t.Fatalf("glob visible despite hidden_actions\nlist: %v", names)
	}
	for _, want := range []string{
		"filesystem.read", "filesystem.write", "filesystem.edit", "filesystem.grep",
	} {
		if !hasName(names, want) {
			t.Errorf("%s missing (only glob should be hidden)\nlist: %v", want, names)
		}
	}
}

func TestSG8_DenyBot_ReproducesDocBehaviour(t *testing.T) {
	app := &appmgr.RuntimeApp{
		Meta: &appmgr.App{AppID: "deny-bot", Enabled: true},
		Definition: &schema.AppDefinition{
			Agents: []schema.Agent{{
				ID: "main", Role: "assistant",
				Brain: schema.Brain{Provider: "openai", Model: "gpt-4o-mini"},
			}},
			Tools: &schema.ToolsBlock{
				Capabilities: &schema.CapabilitiesConfig{
					DefaultPolicy: schema.CapAuto,
					Deny: []schema.CapabilityGrant{
						{Module: "filesystem", Tools: []string{"glob"}},
					},
				},
			},
		},
	}
	universe := []policy.AvailableAction{
		catalogTool("filesystem", "read", tool.RiskLow),
		catalogTool("filesystem", "write", tool.RiskMedium),
		catalogTool("filesystem", "edit", tool.RiskMedium),
		catalogTool("filesystem", "glob", tool.RiskLow),
		catalogTool("filesystem", "grep", tool.RiskLow),
	}

	names, _ := runSG8Scenario(t, app, universe)

	if hasName(names, "filesystem.glob") {
		t.Fatalf("glob visible despite deny\nlist: %v", names)
	}
	for _, want := range []string{
		"filesystem.read", "filesystem.write", "filesystem.edit", "filesystem.grep",
	} {
		if !hasName(names, want) {
			t.Errorf("%s missing\nlist: %v", want, names)
		}
	}
}

func TestSG8_DenyBot_RuntimeAlsoBlocks(t *testing.T) {
	apps, _ := buildAppWithCaps(t, &schema.CapabilitiesConfig{
		DefaultPolicy: schema.CapAuto,
		Deny: []schema.CapabilityGrant{
			{Module: "filesystem", Tools: []string{"glob"}},
		},
	})
	sess := &stubSessions{state: okState(t), appendSeq: 1}
	lc := &stubLLM{responses: []*llm.ChatResponse{
		{ToolCalls: []llm.ChatToolCall{{ID: "c1", Name: "filesystem.glob"}}},
		{Content: "cannot"},
	}}
	disp := &captureDispatcher{}
	e := newEngine(t, apps, sess, lc)
	e.Dispatcher = disp
	e.PolicyEvaluator = &runtime.DefaultPolicyEvaluator{
		Lookup: &staticLookup{m: map[string]*tool.Spec{
			"filesystem.glob": {Name: "glob", RiskLevel: tool.RiskLow},
		}},
	}

	if _, err := e.Run(context.Background(), runtime.TurnInput{
		AppID: "app-1", SessionID: "sess-1", UserID: "u",
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if disp.count != 0 {
		t.Fatalf("deny must block runtime dispatch, dispatcher count = %d", disp.count)
	}
	tr := sess.findAppend(sessionstore.EventToolResult)
	if tr == nil || tr.Tool == nil || tr.Tool.Status != "errored" {
		t.Fatalf("expected errored tool_result, got %+v", tr)
	}
}

func TestSG8_SubAgentIsolation_ReproducesDocPattern(t *testing.T) {
	app := &appmgr.RuntimeApp{
		Meta: &appmgr.App{AppID: "iso", Enabled: true},
		Definition: &schema.AppDefinition{
			Agents: []schema.Agent{{
				ID:    "reader",
				Brain: schema.Brain{Provider: "openai", Model: "gpt-4o-mini"},
				Modules: schema.AgentModules{
					{ID: "filesystem", Tools: []string{"read", "glob", "grep"}},
					{ID: "memory"},
				},
			}},
			Tools: &schema.ToolsBlock{
				Capabilities: &schema.CapabilitiesConfig{
					DefaultPolicy: schema.CapAuto,
				},
			},
		},
	}
	universe := []policy.AvailableAction{
		catalogTool("filesystem", "read", tool.RiskLow),
		catalogTool("filesystem", "write", tool.RiskMedium),
		catalogTool("filesystem", "edit", tool.RiskMedium),
		catalogTool("filesystem", "glob", tool.RiskLow),
		catalogTool("filesystem", "grep", tool.RiskLow),
		catalogTool("memory", "store", tool.RiskLow),
		catalogTool("memory", "recall", tool.RiskLow),
		catalogTool("shell", "bash", tool.RiskLow),
	}

	names, _ := runSG8Scenario(t, app, universe)

	mustSee := []string{"filesystem.read", "filesystem.glob", "filesystem.grep",
		"memory.store", "memory.recall"}
	mustNotSee := []string{"filesystem.write", "filesystem.edit", "shell.bash"}

	for _, want := range mustSee {
		if !hasName(names, want) {
			t.Errorf("MUST see %s\nlist: %v", want, names)
		}
	}
	for _, blocked := range mustNotSee {
		if hasName(names, blocked) {
			t.Errorf("MUST NOT see %s (sub-agent widening parent)\nlist: %v", blocked, names)
		}
	}
}

func TestSG8_ApprovalBot_PointerToSG5E2E(t *testing.T) {

	if _, ok := any(&runtime.DefaultPolicyEvaluator{}).(interface {
		Evaluate(context.Context, runtime.EvaluateInput) policy.Decision
	}); !ok {
		t.Fatal("DefaultPolicyEvaluator must implement PolicyEvaluator")
	}
	if !policy.IsSystemModule("context_builder") {
		t.Fatal("context_builder system module bypass missing")
	}
	t.Logf("✓ approval-bot E2E covered in sg5_e2e_test.go::TestSG5_E2E_ApprovalBotScenario")
}

func TestSG8_AllScenariosCovered_DocReference(t *testing.T) {
	t.Log("\nSG-8 doc conformity coverage map:\n" +
		"  security-02-gates.md (gate 2 risk)             → TestSG8_GatesBot_ReproducesDocTranscript\n" +
		"  security-04-hidden-vs-deny.md (hidden)         → TestSG8_HiddenBot_ReproducesDocBehaviour\n" +
		"  security-04-hidden-vs-deny.md (deny LLM view)  → TestSG8_DenyBot_ReproducesDocBehaviour\n" +
		"  security-04-hidden-vs-deny.md (deny runtime)   → TestSG8_DenyBot_RuntimeAlsoBlocks\n" +
		"  advanced-01-sub-agent-isolation.md             → TestSG8_SubAgentIsolation_ReproducesDocPattern\n" +
		"  security-01-approval.md (full flow)            → TestSG5_E2E_ApprovalBotScenario (in sg5_e2e_test.go)\n" +
		"  security-01-approval.md (denying)              → TestSG5_E2E_DenyScenario (in sg5_e2e_test.go)\n" +
		"  security-01-approval.md (deny>approve)         → TestSG5_E2E_ResolutionOrder_DenyOverApprove\n")
}

var _ = strings.Contains
var _ = time.Now
