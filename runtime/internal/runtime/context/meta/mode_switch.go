package meta

import (
	"context"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/runtime"
)

// ModeSwitcher performs an agent-initiated mode change. It is injected by the
// daemon (the engine has the app's declared modes and owns the session), so
// this package stays free of that wiring. Nil unless the app opts in with
// runtime.agent_can_switch_mode - and the change_mode tool is only ever offered
// in that case, so a nil here is a wiring error, not a normal state.
//
// The implementation validates the target mode, runs whatever confirmation the
// switch requires (a user can cancel it), and applies the change. It returns the
// mode that is active afterwards, or an error whose text is surfaced verbatim to
// the agent (an unknown mode, or the user having cancelled the switch).
type ModeSwitcher interface {
	SwitchMode(ctx context.Context, call runtime.ToolInvocation, targetMode, reason string) (SwitchedMode, error)
}

// SwitchedMode describes the mode the agent just entered, so the change_mode
// result can hand the agent its new operating instructions immediately - not
// wait for the next turn's context to catch up.
type SwitchedMode struct {
	ID           string
	Label        string
	Description  string
	Instructions string // the mode's own system_prompt, if any
}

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
