package server

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/policy/approval"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/context/meta"
	"github.com/google/uuid"
)

// modeSwitchConfirmWindow is how long a change_mode waits, showing the user a
// draining bar above the composer, before it takes effect. The switch is
// opt-OUT: it goes through automatically when the window elapses; the user only
// acts to CANCEL it. Kept as a constant so it is trivial to change (e.g. 10s)
// in one place.
const modeSwitchConfirmWindow = 10 * time.Second

// modeSwitchBridge implements meta.ModeSwitcher: an agent's change_mode tool.
// It validates the target mode, then gives the user modeSwitchConfirmWindow to
// cancel before applying the switch (via the same mode_switch event the manual
// switch uses, so the projection sets ActiveMode exactly as always). Cancelled
// → the mode is unchanged and the agent is told the user refused.
type modeSwitchBridge struct {
	apps  appmgr.Manager
	store *sessionstore.Bus
	reg   *approval.Registry
}

func (b *modeSwitchBridge) SwitchMode(ctx context.Context, call runtime.ToolInvocation, targetMode, reason string) (meta.SwitchedMode, error) {
	def, err := b.apps.GetManifest(ctx, call.AppID)
	if err != nil || def == nil || def.Runtime == nil {
		return meta.SwitchedMode{}, fmt.Errorf("this app has no modes to switch to")
	}
	modes := def.Runtime.Modes
	if len(modes) == 0 {
		return meta.SwitchedMode{}, fmt.Errorf("this app has no modes to switch to")
	}
	md, ok := modes[targetMode]
	if !ok {
		return meta.SwitchedMode{}, fmt.Errorf("unknown mode %q; available modes: %s", targetMode, sortedModeIDs(modes))
	}

	fromMode := b.currentMode(call.SessionID, def.Runtime.DefaultMode)
	if fromMode == targetMode {
		// Already there - nothing to confirm, nothing to change.
		return meta.SwitchedMode{ID: targetMode, Label: md.Label, Description: md.Description, Instructions: md.SystemPrompt}, nil
	}

	// Ask for confirmation with an opt-out window: emit a pending event the
	// client shows as a draining bar, then wait. Timeout = go ahead; an explicit
	// resolve (the user hit Cancel) = refuse.
	if b.reg != nil {
		requestID := uuid.NewString()
		pending := b.reg.Arm(requestID)
		b.emitModePending(ctx, call, requestID, fromMode, targetMode, labelOf(modes, fromMode), md.Label, reason)

		res := pending.Wait(ctx, modeSwitchConfirmWindow)
		switch res.Result {
		case approval.ResultTimeout:
			// Window elapsed with no cancel → proceed.
		case approval.ResultApproved, approval.ResultApprovedAlways:
			// An explicit allow (e.g. a gate hook) → proceed.
		default:
			// ResultDenied / ResultCancelled → the user refused, or the turn was
			// cancelled. Tell the client to drop the bar and the agent it was
			// refused. The mode is unchanged.
			b.emitModeResolved(ctx, call, requestID, "cancelled")
			return meta.SwitchedMode{}, fmt.Errorf("the user cancelled the switch to mode %q; you are still in mode %q", targetMode, fromMode)
		}
		b.emitModeResolved(ctx, call, requestID, "applied")
	}

	if err := b.applySwitch(ctx, call, targetMode, reason); err != nil {
		return meta.SwitchedMode{}, err
	}
	return meta.SwitchedMode{
		ID:           targetMode,
		Label:        md.Label,
		Description:  md.Description,
		Instructions: md.SystemPrompt,
	}, nil
}

// currentMode reads the session's active mode, falling back to the app default.
func (b *modeSwitchBridge) currentMode(sessionID, defaultMode string) string {
	if b.store != nil && sessionID != "" {
		if st, err := b.store.State(sessionID); err == nil && st != nil {
			if m := st.Snapshot().ActiveMode; m != "" {
				return m
			}
		}
	}
	return defaultMode
}

// applySwitch appends the mode_switch system event - the exact same one the
// manual (user-driven) switch uses - so the projection sets ActiveMode.
func (b *modeSwitchBridge) applySwitch(ctx context.Context, call runtime.ToolInvocation, targetMode, reason string) error {
	content := "Mode switched to: " + targetMode
	if reason != "" {
		content += " (" + reason + ")"
	}
	_, err := b.store.AppendDurable(ctx, sessionstore.Event{
		Type:      sessionstore.EventSystemMessage,
		SessionID: call.SessionID,
		AppID:     call.AppID,
		UserID:    call.UserID,
		Message: &sessionstore.MessagePayload{
			Role:    "system",
			Content: content,
			Extra: map[string]any{
				"source":   "mode_switch",
				"mode_id":  targetMode,
				"position": "append",
			},
		},
	})
	if err != nil {
		return fmt.Errorf("apply mode switch: %w", err)
	}
	return nil
}

// emitModePending emits the approval-shaped event the client renders as the
// "agent is switching from X to Y" bar above the composer. Kind "mode_switch"
// tells the client to draw the draining bar rather than the normal approval UI.
func (b *modeSwitchBridge) emitModePending(ctx context.Context, call runtime.ToolInvocation, requestID, from, to, fromLabel, toLabel, reason string) {
	_, _ = b.store.AppendDurable(ctx, sessionstore.Event{
		Type:      sessionstore.EventApprovalRequest,
		SessionID: call.SessionID,
		AppID:     call.AppID,
		UserID:    call.UserID,
		Approval: &sessionstore.ApprovalPayload{
			ID:       requestID,
			Kind:     "mode_switch",
			Status:   "pending",
			Reason:   reason,
			ToolName: "change_mode",
			CallID:   call.CallID,
			Payload: map[string]any{
				"from":       from,
				"to":         to,
				"from_label": fromLabel,
				"to_label":   toLabel,
				"timeout_ms": modeSwitchConfirmWindow.Milliseconds(),
			},
		},
	})
}

// emitModeResolved closes out the pending bar: "applied" (window elapsed / went
// through) or "cancelled" (the user cancelled).
func (b *modeSwitchBridge) emitModeResolved(ctx context.Context, call runtime.ToolInvocation, requestID, outcome string) {
	evType := sessionstore.EventApprovalGranted
	if outcome == "cancelled" {
		evType = sessionstore.EventApprovalDenied
	}
	_, _ = b.store.AppendDurable(ctx, sessionstore.Event{
		Type:      evType,
		SessionID: call.SessionID,
		AppID:     call.AppID,
		UserID:    call.UserID,
		Approval: &sessionstore.ApprovalPayload{
			ID:     requestID,
			Kind:   "mode_switch",
			Status: outcome,
		},
	})
}

func labelOf(modes map[string]schema.ModeDef, id string) string {
	if md, ok := modes[id]; ok && md.Label != "" {
		return md.Label
	}
	return id
}

func sortedModeIDs(modes map[string]schema.ModeDef) string {
	ids := make([]string, 0, len(modes))
	for id := range modes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return strings.Join(ids, ", ")
}
