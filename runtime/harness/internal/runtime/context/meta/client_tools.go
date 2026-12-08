package meta

import (
	"context"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
)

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
