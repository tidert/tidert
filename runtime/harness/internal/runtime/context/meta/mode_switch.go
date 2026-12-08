package meta

import (
	"context"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
)

func (m *MetaDispatcher) handleChangeMode(ctx context.Context, call runtime.ToolInvocation) runtime.ToolOutcome {
	if m.ModeSwitch == nil {
		return errored("change_mode is not available: this app does not allow switching modes")
	}
	target := strings.TrimSpace(firstString(call.Args, "mode", "mode_id", "to"))
	if target == "" {
		return errored("change_mode: 'mode' is required - pass the id of a mode listed in your instructions")
	}
	reason := strings.TrimSpace(firstString(call.Args, "reason"))
	sw, err := m.ModeSwitch.SwitchMode(ctx, call, target, reason)
	if err != nil {
		return errored("change_mode: " + err.Error())
	}
	out := map[string]any{
		"active_mode": sw.ID,
		"status":      "switched",
	}
	if sw.Label != "" {
		out["label"] = sw.Label
	}
	if sw.Instructions != "" {
		// The new mode's own instructions - follow these from now on.
		out["instructions"] = sw.Instructions
	}
	out["note"] = "You are now in mode \"" + sw.ID + "\". Follow its instructions above; the tools it allows apply from here on."
	return jsonOutcome(out)
}
