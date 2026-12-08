package server

import (
	"context"
	"errors"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/agentrun"

	"github.com/google/uuid"

	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/policy/approval"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

const (
	defaultClientToolTimeout = 60 * time.Second
	maxClientToolOutput      = 64 << 10
)

// clientToolBridge runs an app's ui.client_tools in its web interface: the call
// goes out as an approval request of kind "client_tool" on the conversation the
// person sees, and the app answers it through /approve (approve = result,
// deny = failure). Only tools the app declares are accepted.
type clientToolBridge struct {
	store *sessionstore.Bus
	reg   *approval.Registry
	apps  appmgr.Manager
}

func (b *clientToolBridge) declared(ctx context.Context, appID, name string) (schema.ClientTool, bool) {
	if b.apps == nil {
		return schema.ClientTool{}, false
	}
	app, err := b.apps.Get(ctx, appID)
	if err != nil || app == nil || app.Definition == nil || app.Definition.UI == nil {
		return schema.ClientTool{}, false
	}
	for _, t := range app.Definition.UI.ClientTools {
		if t.Name == name {
			return t, true
		}
	}
	return schema.ClientTool{}, false
}

func (b *clientToolBridge) RunClientTool(ctx context.Context, req agentrun.ClientToolRequest) (agentrun.ClientToolResult, error) {
	if b == nil || b.store == nil || b.reg == nil {
		return agentrun.ClientToolResult{}, errors.New("app tools are not wired")
	}
	def, ok := b.declared(ctx, req.AppID, req.Name)
	if !ok {
		return agentrun.ClientToolResult{}, errors.New("no such app tool (declare it in ui.client_tools)")
	}
	if def.Display {
		return agentrun.ClientToolResult{Shown: true}, nil
	}
	// A sub-agent's call is answered by the interface of the conversation the
	// person has open: the root session.
	sid := req.SessionID
	if root, _, isSub := sessionstore.SubAgentSession(sid); isSub {
		sid = root
	}
	if sid == "" {
		return agentrun.ClientToolResult{}, errors.New("no conversation to run it in")
	}

	id := uuid.NewString()
	pending := b.reg.Arm(id)
	if _, err := b.store.AppendDurable(ctx, sessionstore.Event{
		Type:      sessionstore.EventApprovalRequest,
		SessionID: sid,
		AppID:     req.AppID,
		UserID:    req.UserID,
		Approval: &sessionstore.ApprovalPayload{
			ID:     id,
			Kind:   "client_tool",
			Status: "pending",
			Reason: req.Name,
			Payload: map[string]any{
				"tool":   req.Name,
				"params": req.Args,
			},
		},
	}); err != nil {
		return agentrun.ClientToolResult{}, err
	}

	timeout := defaultClientToolTimeout
	if def.Timeout > 0 {
		timeout = time.Duration(def.Timeout) * time.Second
	}
	res := pending.Wait(ctx, timeout)
	out := res.Reason
	if len(out) > maxClientToolOutput {
		out = out[:maxClientToolOutput] + "\n[truncated]"
	}
	switch res.Result {
	case approval.ResultApproved, approval.ResultApprovedAlways:
		if out == "" {
			out = "Done."
		}
		return agentrun.ClientToolResult{Output: out}, nil
	case approval.ResultDenied:
		if out == "" {
			out = "the app could not do it"
		}
		return agentrun.ClientToolResult{Output: out, Failed: true}, nil
	case approval.ResultTimeout:
		// Close the request so no interface runs it late.
		_, _ = b.store.AppendDurable(context.WithoutCancel(ctx), sessionstore.Event{
			Type: sessionstore.EventApprovalDenied, SessionID: sid, AppID: req.AppID, UserID: req.UserID,
			Approval: &sessionstore.ApprovalPayload{ID: id, Status: "expired", Reason: "timeout"},
		})
		return agentrun.ClientToolResult{Failed: true,
			Output: "the app did not answer (it may be closed, or not support this action). Go on without it, or tell the user."}, nil
	default:
		return agentrun.ClientToolResult{}, errors.New("cancelled")
	}
}

var _ agentrun.ClientToolBridge = (*clientToolBridge)(nil)
