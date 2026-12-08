package meta

import (
	"context"
	"encoding/json"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
)

func (m *MetaDispatcher) handleFunction(ctx context.Context, name string, call runtime.ToolInvocation) runtime.ToolOutcome {
	if m.Functions == nil {
		return errored("app functions are not available here")
	}
	res, err := m.Functions.RunFunction(ctx, FunctionRequest{
		SessionID: call.SessionID,
		AppID:     call.AppID,
		UserID:    call.UserID,
		Name:      name,
		Args:      call.Args,
	})
	if err != nil {
		return errored(name + ": " + err.Error())
	}
	if res.Failed {
		return errored(name + ": " + res.Reason)
	}
	switch v := res.Output.(type) {
	case nil:
		return textOutcome("Done.")
	case string:
		return textOutcome(v)
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return textOutcome("Done.")
		}
		return textOutcome(string(b))
	}
}
