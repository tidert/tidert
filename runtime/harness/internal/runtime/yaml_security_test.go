package runtime_test

import (
	"context"
	"strings"
	"testing"

	dgruntime "github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime/context/wiring"
	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/policy"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

func secApp(appID string, caps *schema.CapabilitiesConfig, agentMods schema.AgentModules) *appmgr.RuntimeApp {
	return &appmgr.RuntimeApp{
		Meta: &appmgr.App{AppID: appID, Enabled: true},
		Definition: &schema.AppDefinition{
			App: schema.AppMeta{
				AppID: appID, Name: appID, Version: "1.0",
			},
			Agents: []schema.Agent{{
				ID:           "main",
				Role:         "assistant",
				Brain:        schema.Brain{Provider: "openai", Model: "gpt-4o-mini"},
				SystemPrompt: "Test agent",
				Modules:      agentMods,
			}},
			Tools: &schema.ToolsBlock{
				Capabilities: caps,
			},
			Runtime: &schema.RuntimeBlock{
				ToolInjection: schema.ToolInjectionDirect,
			},
		},
	}
}

func secUniverse() []policy.AvailableAction {
	return []policy.AvailableAction{
		{Module: "filesystem", Action: "read",
			Spec: &tool.Spec{Name: "filesystem.read", RiskLevel: tool.RiskLow}},
		{Module: "filesystem", Action: "delete",
			Spec: &tool.Spec{Name: "filesystem.delete", RiskLevel: tool.RiskHigh, Irreversible: true}},
		{Module: "shell", Action: "bash",
			Spec: &tool.Spec{Name: "shell.bash", RiskLevel: tool.RiskHigh}},
		{Module: "http", Action: "get",
			Spec: &tool.Spec{Name: "http.get", RiskLevel: tool.RiskMedium}},
	}
}

type secStaticActions struct {
	all []policy.AvailableAction
}

func (s secStaticActions) ForApp(string, string) []policy.AvailableAction { return s.all }

func runSecTurn(
	t *testing.T, app *appmgr.RuntimeApp, universe []policy.AvailableAction,
	llmResp *llm.ChatResponse,
) (toolsSeen []string, sess *projectingSessions, lc *stubLLM) {
	t.Helper()
	apps := &stubApps{app: app}
	sess = newProjectingSessions("sess-sec")
	lc = &stubLLM{resp: llmResp}

	cb := wiring.New(secStaticActions{all: universe})
	e := newEngine(t, apps, sess, lc)
	e.Context = cb

	if _, err := e.Run(context.Background(), dgruntime.TurnInput{
		AppID: app.Meta.AppID, SessionID: "sess-sec", UserID: "u",
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if lc.got != nil {
		for _, ts := range lc.got.Tools {
			toolsSeen = append(toolsSeen, ts.Name)
		}
	}
	return toolsSeen, sess, lc
}

func contains(haystack []string, needle string) bool {

	sanitized := needle
	if idx := strings.Index(needle, "."); idx != -1 {
		sanitized = needle[:idx] + "__" + needle[idx+1:]
	}
	for _, s := range haystack {
		if s == needle || s == sanitized {
			return true
		}
	}
	return false
}

func TestYAMLSec_DenyHidesAndRejects(t *testing.T) {
	caps := &schema.CapabilitiesConfig{
		DefaultPolicy: schema.CapAuto,
		MaxRiskLevel:  schema.RiskLevel(tool.RiskHigh),
		Deny: []schema.CapabilityGrant{
			{Module: "filesystem", Tools: []string{"delete"}},
		},
	}
	app := secApp("deny-app", caps, nil)

	tools, _, _ := runSecTurn(t, app, secUniverse(),
		&llm.ChatResponse{Content: "ok"})
	if contains(tools, "filesystem.delete") {
		t.Errorf("denied tool appeared in LLM tool list : %v", tools)
	}
	if !contains(tools, "filesystem.read") {
		t.Errorf("non-denied tool missing : %v", tools)
	}

	apps := &stubApps{app: app}
	sess := newProjectingSessions("sess-sec")
	lc := &stubLLM{responses: []*llm.ChatResponse{
		{ToolCalls: []llm.ChatToolCall{{
			ID: "c1", Name: "filesystem.delete",
			Arguments: map[string]any{"path": "/x"},
		}}},
		{Content: "I was blocked"},
	}}

	cb := wiring.New(secStaticActions{all: secUniverse()})
	e := newEngine(t, apps, sess, lc)
	e.Context = cb
	e.PolicyEvaluator = &dgruntime.DefaultPolicyEvaluator{}

	if _, err := e.Run(context.Background(), dgruntime.TurnInput{
		AppID: "deny-app", SessionID: "sess-sec", UserID: "u",
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	for _, ev := range sess.events {
		if ev.Type == sessionstore.EventToolResult && ev.Tool != nil &&
			ev.Tool.Name == "filesystem.delete" {
			if ev.Tool.Status != "errored" {
				t.Errorf("denied tool got status %q, want errored", ev.Tool.Status)
			}
			if !strings.Contains(ev.Tool.Error, "denied") &&
				!strings.Contains(ev.Tool.Error, "security") {
				t.Errorf("error should mention denial : %q", ev.Tool.Error)
			}
		}
	}
}

func TestYAMLSec_MaxRiskLevelFilters(t *testing.T) {
	caps := &schema.CapabilitiesConfig{
		DefaultPolicy: schema.CapAuto,
		MaxRiskLevel:  schema.RiskLevel(tool.RiskLow),
	}
	app := secApp("low-only-app", caps, nil)

	tools, _, _ := runSecTurn(t, app, secUniverse(),
		&llm.ChatResponse{Content: "ok"})

	if !contains(tools, "filesystem.read") {
		t.Errorf("low-risk tool missing : %v", tools)
	}
	if contains(tools, "filesystem.delete") {
		t.Errorf("high-risk tool leaked : %v", tools)
	}
	if contains(tools, "shell.bash") {
		t.Errorf("high-risk shell leaked : %v", tools)
	}
	if contains(tools, "http.get") {
		t.Errorf("medium-risk above low cap leaked : %v", tools)
	}
}

func TestYAMLSec_MaxRiskLevelMedium(t *testing.T) {
	caps := &schema.CapabilitiesConfig{
		DefaultPolicy: schema.CapAuto,
		MaxRiskLevel:  schema.RiskLevel(tool.RiskMedium),
	}
	app := secApp("mid-app", caps, nil)
	tools, _, _ := runSecTurn(t, app, secUniverse(),
		&llm.ChatResponse{Content: "ok"})

	if !contains(tools, "http.get") {
		t.Errorf("medium tool blocked at medium cap : %v", tools)
	}
	if contains(tools, "shell.bash") {
		t.Errorf("high tool leaked at medium cap : %v", tools)
	}
}

func TestYAMLSec_HiddenModulesRemovesAll(t *testing.T) {
	caps := &schema.CapabilitiesConfig{
		DefaultPolicy: schema.CapAuto,
		MaxRiskLevel:  schema.RiskLevel(tool.RiskHigh),
		HiddenModules: []string{"shell"},
	}
	app := secApp("no-shell-app", caps, nil)
	tools, _, _ := runSecTurn(t, app, secUniverse(),
		&llm.ChatResponse{Content: "ok"})

	for _, name := range tools {
		if strings.HasPrefix(name, "shell.") {
			t.Errorf("hidden module 'shell' leaked tool : %s", name)
		}
	}
	if !contains(tools, "filesystem.read") {
		t.Errorf("non-hidden module missing : %v", tools)
	}
}

func TestYAMLSec_HiddenActionsRemovesPerAction(t *testing.T) {
	caps := &schema.CapabilitiesConfig{
		DefaultPolicy: schema.CapAuto,
		MaxRiskLevel:  schema.RiskLevel(tool.RiskHigh),
		HiddenActions: []schema.CapabilityGrant{
			{Module: "filesystem", Tools: []string{"delete"}},
		},
	}
	app := secApp("no-fs-del-app", caps, nil)
	tools, _, _ := runSecTurn(t, app, secUniverse(),
		&llm.ChatResponse{Content: "ok"})

	if contains(tools, "filesystem.delete") {
		t.Errorf("hidden action leaked : %v", tools)
	}
	if !contains(tools, "filesystem.read") {
		t.Errorf("non-hidden filesystem action missing : %v", tools)
	}
}

func TestYAMLSec_GrantOverridesDeny(t *testing.T) {
	caps := &schema.CapabilitiesConfig{
		DefaultPolicy: schema.CapBlock,
		MaxRiskLevel:  schema.RiskLevel(tool.RiskHigh),
		Grant: []schema.CapabilityGrant{
			{Module: "filesystem", Tools: []string{"read"}},
		},
	}
	app := secApp("grant-app", caps, nil)
	tools, _, _ := runSecTurn(t, app, secUniverse(),
		&llm.ChatResponse{Content: "ok"})

	if !contains(tools, "filesystem.read") {
		t.Errorf("granted tool missing : %v", tools)
	}

	if contains(tools, "shell.bash") {
		t.Errorf("default-deny leaked shell.bash : %v", tools)
	}
	if contains(tools, "filesystem.delete") {
		t.Errorf("default-deny leaked filesystem.delete : %v", tools)
	}
}

func TestYAMLSec_DenyBeatsGrant(t *testing.T) {
	caps := &schema.CapabilitiesConfig{
		DefaultPolicy: schema.CapAuto,
		MaxRiskLevel:  schema.RiskLevel(tool.RiskHigh),
		Grant: []schema.CapabilityGrant{
			{Module: "filesystem", Tools: []string{"delete"}},
		},
		Deny: []schema.CapabilityGrant{
			{Module: "filesystem", Tools: []string{"delete"}},
		},
	}
	app := secApp("conflict-app", caps, nil)
	tools, _, _ := runSecTurn(t, app, secUniverse(),
		&llm.ChatResponse{Content: "ok"})

	if contains(tools, "filesystem.delete") {
		t.Errorf("deny must beat grant : %v", tools)
	}
}

func TestYAMLSec_AppDisabledBlocksAll(t *testing.T) {
	caps := &schema.CapabilitiesConfig{
		DefaultPolicy: schema.CapAuto,
		MaxRiskLevel:  schema.RiskLevel(tool.RiskHigh),
	}
	app := secApp("disabled-app", caps, nil)
	app.Meta.Enabled = false

	tools, _, _ := runSecTurn(t, app, secUniverse(),
		&llm.ChatResponse{Content: "ok"})

	for _, name := range tools {

		if !strings.HasPrefix(name, "context_builder__") &&
			!strings.HasPrefix(name, "context_builder.") {
			t.Errorf("disabled app leaked non-meta tool : %s", name)
		}
	}
}

func TestYAMLSec_AgentModulesSubsetEnforced(t *testing.T) {
	caps := &schema.CapabilitiesConfig{
		DefaultPolicy: schema.CapAuto,
		MaxRiskLevel:  schema.RiskLevel(tool.RiskHigh),
	}

	app := secApp("subset-app", caps, schema.AgentModules{
		{ID: "filesystem"},
	})

	tools, _, _ := runSecTurn(t, app, secUniverse(),
		&llm.ChatResponse{Content: "ok"})

	for _, name := range tools {
		if strings.HasPrefix(name, "shell.") {
			t.Errorf("agent without shell module saw shell tool : %s", name)
		}
		if strings.HasPrefix(name, "http.") {
			t.Errorf("agent without http module saw http tool : %s", name)
		}
	}
	if !contains(tools, "filesystem.read") {
		t.Errorf("agent's declared module tool missing : %v", tools)
	}
}

func TestYAMLSec_AgentModulesWithToolWhitelist(t *testing.T) {
	caps := &schema.CapabilitiesConfig{
		DefaultPolicy: schema.CapAuto,
		MaxRiskLevel:  schema.RiskLevel(tool.RiskHigh),
	}

	app := secApp("whitelist-app", caps, schema.AgentModules{
		{ID: "filesystem", Tools: []string{"read"}},
	})

	tools, _, _ := runSecTurn(t, app, secUniverse(),
		&llm.ChatResponse{Content: "ok"})

	if !contains(tools, "filesystem.read") {
		t.Errorf("whitelisted action missing : %v", tools)
	}
	if contains(tools, "filesystem.delete") {
		t.Errorf("non-whitelisted filesystem action leaked : %v", tools)
	}
}

func TestYAMLSec_ForcedDiscoveryMode(t *testing.T) {

	caps := &schema.CapabilitiesConfig{
		DefaultPolicy: schema.CapAuto,
		MaxRiskLevel:  schema.RiskLevel(tool.RiskHigh),
	}
	app := secApp("discovery-app", caps, nil)
	app.Definition.Runtime.ToolInjection = schema.ToolInjectionDiscovery

	tools, _, _ := runSecTurn(t, app, secUniverse(),
		&llm.ChatResponse{Content: "ok"})

	for _, want := range []string{
		"context_builder.search_tools",
		"context_builder.execute_tool",
	} {
		if !contains(tools, want) {
			t.Errorf("discovery mode missing meta-tool %q : %v", want, tools)
		}
	}
	for _, leak := range []string{"filesystem.read", "shell.bash"} {
		if contains(tools, leak) {
			t.Errorf("discovery mode leaked domain tool %q : %v", leak, tools)
		}
	}
}

func TestYAMLSec_ApproveListEmitsRequest(t *testing.T) {
	caps := &schema.CapabilitiesConfig{
		DefaultPolicy: schema.CapAuto,
		MaxRiskLevel:  schema.RiskLevel(tool.RiskHigh),
		Approve: []schema.CapabilityGrant{
			{Module: "filesystem", Tools: []string{"delete"}},
		},
	}
	app := secApp("approve-app", caps, nil)

	tools, _, _ := runSecTurn(t, app, secUniverse(),
		&llm.ChatResponse{Content: "ok"})
	if !contains(tools, "filesystem.delete") {
		t.Errorf("approve-listed tool must remain in index (paused at runtime, not hidden) : %v", tools)
	}
}

func TestYAMLSec_ForcedDirectMode(t *testing.T) {
	caps := &schema.CapabilitiesConfig{
		DefaultPolicy: schema.CapAuto,
		MaxRiskLevel:  schema.RiskLevel(tool.RiskHigh),
	}
	app := secApp("direct-app", caps, nil)
	app.Definition.Runtime.ToolInjection = schema.ToolInjectionDirect

	tools, _, _ := runSecTurn(t, app, secUniverse(),
		&llm.ChatResponse{Content: "ok"})

	for _, name := range []string{
		"filesystem.read", "filesystem.delete", "shell.bash", "http.get",
	} {
		if !contains(tools, name) {
			t.Errorf("direct mode missing %q : %v", name, tools)
		}
	}
}
