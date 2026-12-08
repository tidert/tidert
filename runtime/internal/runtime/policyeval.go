package runtime

import (
	"context"
	"sync"

	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/policy"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
)

type projectCapsKey struct{}

func WithProjectCaps(ctx context.Context, caps *schema.CapabilitiesConfig) context.Context {
	return context.WithValue(ctx, projectCapsKey{}, caps)
}

func ProjectCapsFromContext(ctx context.Context) *schema.CapabilitiesConfig {
	caps, _ := ctx.Value(projectCapsKey{}).(*schema.CapabilitiesConfig)
	return caps
}

type PolicyEvaluator interface {
	Evaluate(ctx context.Context, in EvaluateInput) policy.Decision
}

type EvaluateInput struct {
	AppID     string
	SessionID string
	UserID    string

	Module string
	Action string

	App   *appmgr.RuntimeApp
	Agent *schema.Agent

	ProjectCaps *schema.CapabilitiesConfig
}

type ToolSpecLookup interface {
	// LookupToolSpec returns the spec of a tool as this app sees it for this user.
	LookupToolSpec(appID, userID, module, action string) *tool.Spec
}

type DefaultPolicyEvaluator struct {
	Lookup ToolSpecLookup

	SessionModules func(sessionID string) []string

	limiters sync.Map
}

func (e *DefaultPolicyEvaluator) sessionGrants(sessionID, module string) bool {
	if e.SessionModules == nil || sessionID == "" || module == "" {
		return false
	}
	for _, m := range e.SessionModules(sessionID) {
		if m == module {
			return true
		}
	}
	return false
}

func (e *DefaultPolicyEvaluator) limiterFor(appID string, caps *schema.CapabilitiesConfig, app *appmgr.RuntimeApp) *policy.RateLimiter {
	if v, ok := e.limiters.Load(appID); ok {
		return v.(*policy.RateLimiter)
	}
	merged := map[string]int{}
	if caps != nil {
		for k, v := range caps.RateLimits {
			merged[k] = v
		}
	}
	for k, v := range mcpServerRateLimits(app) {
		merged[k] = v
	}
	lim := policy.NewRateLimiter(merged)
	actual, _ := e.limiters.LoadOrStore(appID, lim)
	return actual.(*policy.RateLimiter)
}

func mcpServerRateLimits(app *appmgr.RuntimeApp) map[string]int {
	mb, ok := mcpModuleBlock(app)
	if !ok || mb.Config == nil {
		return nil
	}
	servers, _ := schema.NormalizeServers(mb.Config["servers"])
	out := map[string]int{}
	for id, sc := range servers {
		if sc.RateLimitRPM > 0 {
			out["mcp_"+id] = sc.RateLimitRPM
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func mcpAllowedServers(app *appmgr.RuntimeApp) map[string]struct{} {
	mb, ok := mcpModuleBlock(app)
	if !ok || mb.Constraints == nil {
		return nil
	}
	raw, ok := mb.Constraints["allowed_servers"]
	if !ok {
		return nil
	}
	set := map[string]struct{}{}
	for _, s := range constraintStringList(raw) {
		set[s] = struct{}{}
	}
	return set
}

func mcpModuleBlock(app *appmgr.RuntimeApp) (schema.ModuleBlock, bool) {
	if app == nil || app.Definition == nil || app.Definition.Tools == nil {
		return schema.ModuleBlock{}, false
	}
	mb, ok := app.Definition.Tools.Modules["mcp"]
	return mb, ok
}

func constraintStringList(raw any) []string {
	switch v := raw.(type) {
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, e := range v {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func (e *DefaultPolicyEvaluator) Evaluate(ctx context.Context, in EvaluateInput) policy.Decision {
	var caps *schema.CapabilitiesConfig
	var appActive bool
	if in.App != nil {
		if in.App.Meta != nil {
			appActive = in.App.Meta.Enabled
		}
		if in.App.Definition != nil && in.App.Definition.Tools != nil && in.App.Definition.Tools.Capabilities != nil {
			caps = in.App.Definition.Tools.Capabilities
		}
	}
	if in.ProjectCaps != nil {
		merged := &schema.CapabilitiesConfig{}
		if caps != nil {
			*merged = *caps
		}
		merged.Grant = append(in.ProjectCaps.Grant, merged.Grant...)
		merged.Deny = append(in.ProjectCaps.Deny, merged.Deny...)
		merged.Approve = append(in.ProjectCaps.Approve, merged.Approve...)
		caps = merged
	}

	var agentModules map[string]policy.AgentModuleAccess
	if in.Agent != nil {
		agentModules = policy.ResolveAgentModules(in.Agent.Modules)
	}
	if e.sessionGrants(in.SessionID, in.Module) {
		merged := &schema.CapabilitiesConfig{}
		if caps != nil {
			*merged = *caps
		}
		merged.Grant = append([]schema.CapabilityGrant{{Module: in.Module}}, merged.Grant...)
		caps = merged
		if agentModules != nil {
			widened := make(map[string]policy.AgentModuleAccess, len(agentModules)+1)
			for k, v := range agentModules {
				widened[k] = v
			}
			widened[in.Module] = policy.AgentModuleAccess{AllActions: true}
			agentModules = widened
		}
	}

	var spec *tool.Spec
	if e.Lookup != nil {
		spec = e.Lookup.LookupToolSpec(in.AppID, in.UserID, in.Module, in.Action)
	}

	inv := policy.Invocation{
		Caller:    policy.CallerLLM,
		AppID:     in.AppID,
		AgentID:   agentID(in.Agent),
		SessionID: in.SessionID,
		UserID:    in.UserID,
		Module:    in.Module,
		Action:    in.Action,
	}
	pc := policy.PolicyContext{
		AppActive:         appActive,
		Capabilities:      caps,
		AgentModules:      agentModules,
		ToolSpec:          spec,
		RateLimiter:       e.limiterFor(in.AppID, caps, in.App),
		MCPAllowedServers: mcpAllowedServers(in.App),
	}
	return policy.RunGates(inv, pc)
}

func agentID(a *schema.Agent) string {
	if a == nil {
		return ""
	}
	return a.ID
}
