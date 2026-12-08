package runtime

import (
	"context"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
)

type specLookup map[string]*tool.Spec

func (s specLookup) LookupToolSpec(_, _, module, action string) *tool.Spec {
	return s[module+"."+action]
}

func restrictedApp(caps *schema.CapabilitiesConfig) (*appmgr.RuntimeApp, *schema.Agent) {
	agent := &schema.Agent{ID: "main", Modules: schema.AgentModules{{ID: "filesystem"}}}
	app := &appmgr.RuntimeApp{
		Meta:       &appmgr.App{AppID: "fluxrt-research", Enabled: true},
		Definition: &schema.AppDefinition{Tools: &schema.ToolsBlock{Capabilities: caps}},
	}
	return app, agent
}

func evaluatorFor(sessions map[string][]string) *DefaultPolicyEvaluator {
	return &DefaultPolicyEvaluator{
		Lookup: specLookup{
			"tasks.create":    {Name: "tasks.create", RiskLevel: tool.RiskMedium},
			"shell.exec":      {Name: "shell.exec", RiskLevel: tool.RiskMedium},
			"filesystem.read": {Name: "filesystem.read", RiskLevel: tool.RiskLow},
		},
		SessionModules: func(sid string) []string { return sessions[sid] },
	}
}

func eval(e *DefaultPolicyEvaluator, app *appmgr.RuntimeApp, agent *schema.Agent, sid, module, action string) bool {
	d := e.Evaluate(context.Background(), EvaluateInput{
		AppID: "fluxrt-research", SessionID: sid, UserID: "alice",
		Module: module, Action: action, App: app, Agent: agent,
	})
	if d.IsBlocking() {
		debugDecision = d.Reason
	}
	return !d.IsBlocking()
}

var debugDecision string

func TestPolicy_SessionGrantedModuleIsCallableOnlyInThatSession(t *testing.T) {
	app, agent := restrictedApp(&schema.CapabilitiesConfig{MaxRiskLevel: "low", Grant: []schema.CapabilityGrant{{Module: "filesystem"}}})
	e := evaluatorFor(map[string][]string{"team-session": {"tasks"}})
	if !eval(e, app, agent, "team-session", "tasks", "create") {
		t.Fatal("a Team session must be able to call tasks.create despite the agent's module list and risk ceiling")
	}
	if eval(e, app, agent, "plain-session", "tasks", "create") {
		t.Fatal("a session without the grant must not reach tasks")
	}
	if eval(e, app, agent, "team-session", "shell", "exec") {
		t.Fatal("the grant must not widen access to any other module")
	}
	if !eval(e, app, agent, "plain-session", "filesystem", "read") {
		t.Fatal("the agent's own modules must keep working: " + debugDecision)
	}
}

func TestPolicy_AnExplicitDenyByTheAppStillWins(t *testing.T) {
	app, agent := restrictedApp(&schema.CapabilitiesConfig{Deny: []schema.CapabilityGrant{{Module: "tasks"}}})
	e := evaluatorFor(map[string][]string{"team-session": {"tasks"}})
	if eval(e, app, agent, "team-session", "tasks", "create") {
		t.Fatal("an app that explicitly denies tasks must stay denied")
	}
}
