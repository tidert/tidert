package runtime

import (
	"context"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/hooks"
)

type HookSource interface {
	ForApp(appID string) *hooks.Engine
	ForAgent(appID, agentID string) []schema.Hook
}

func (e *Engine) fireHook(ctx context.Context, appID string, agent *schemaAgent, fired schema.HookEvent, payload hooks.Payload) hooks.FireResult {
	if e.Hooks == nil {
		return hooks.FireResult{}
	}
	en := e.Hooks.ForApp(appID)
	if en == nil {
		return hooks.FireResult{}
	}
	var agentHooks []schema.Hook
	if agent != nil {
		payload.AgentID = agent.ID
		agentHooks = e.Hooks.ForAgent(appID, agent.ID)
	}
	return en.Fire(ctx, fired, agentHooks, payload)
}

func (e *Engine) fireHookGate(ctx context.Context, appID string, agent *schemaAgent, fired schema.HookEvent, payload hooks.Payload) *hooks.GateDecision {
	if e.Hooks == nil {
		return nil
	}
	en := e.Hooks.ForApp(appID)
	if en == nil {
		return nil
	}
	var agentHooks []schema.Hook
	if agent != nil {
		payload.AgentID = agent.ID
		agentHooks = e.Hooks.ForAgent(appID, agent.ID)
	}
	res := en.Fire(ctx, fired, agentHooks, payload)
	return res.Gate
}

func (e *Engine) FireLifecycle(ctx context.Context, event schema.HookEvent, appID, sessionID, userID string) hooks.FireResult {
	if e == nil || e.Hooks == nil || appID == "" {
		return hooks.FireResult{}
	}
	var agent *schema.Agent
	if e.Apps != nil {
		if app, err := e.Apps.Get(ctx, appID); err == nil &&
			app != nil && app.Definition != nil && len(app.Definition.Agents) > 0 {
			agent = &app.Definition.Agents[0]
		}
	}
	return e.fireHook(ctx, appID, agent, event, hooks.Payload{
		AppID: appID, SessionID: sessionID, UserID: userID,
	})
}

type schemaAgent = schema.Agent
