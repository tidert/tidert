package meta

import (
	"context"

	"github.com/fluxrt/fluxrt/runtime/internal/runtime"
)

// ClientToolRequest is one call of an app's ui.client_tools entry.
type ClientToolRequest struct {
	SessionID string
	AppID     string
	UserID    string
	Name      string
	Args      map[string]any
}

// ClientToolResult: Shown for a display tool (nothing to wait for); otherwise
// Output is what the app returned, or Failed with the reason.
type ClientToolResult struct {
	Shown  bool
	Output string
	Failed bool
}

type ClientToolBridge interface {
	RunClientTool(ctx context.Context, req ClientToolRequest) (ClientToolResult, error)
}

func (m *MetaDispatcher) handleClientTool(ctx context.Context, name string, call runtime.ToolInvocation) runtime.ToolOutcome {
	if m.ClientTools == nil {
		return errored("app tools are not available here")
	}
	res, err := m.ClientTools.RunClientTool(ctx, ClientToolRequest{
		SessionID: call.SessionID,
		AppID:     call.AppID,
		UserID:    call.UserID,
		Name:      name,
		Args:      call.Args,
	})
	if err != nil {
		return errored(name + ": " + err.Error())
	}
	if res.Shown {
		return textOutcome("Shown to the user.")
	}
	if res.Failed {
		return errored(name + ": " + res.Output)
	}
	return textOutcome(res.Output)
}
