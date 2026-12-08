package turn

import (
	"context"
	"fmt"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

const RecoveryReason = "daemon_restarted"

func RecoverInFlight(ctx context.Context, snap sessionstore.SessionSnapshot, sink EventSink) (int, error) {
	if snap.CurrentTurnID == "" {
		return 0, nil
	}
	phase := Phase(snap.CurrentTurnPhase)
	if !phase.IsInFlight() && phase != PhasePending {
		return 0, nil
	}
	stale := snap.CurrentTurnID

	errEv := sessionstore.Event{
		Type:          sessionstore.EventError,
		SessionID:     snap.SessionID,
		AppID:         snap.AppID,
		UserID:        snap.UserID,
		CorrelationID: stale,
		Error: &sessionstore.ErrorPayload{
			Code:    RecoveryReason,
			Source:  "turn.recovery",
			Message: fmt.Sprintf("turn %s was in phase %q at daemon restart", stale, phase),
		},
	}
	if _, err := sink.AppendDurable(ctx, errEv); err != nil {
		return 0, fmt.Errorf("turn.recovery: emit error: %w", err)
	}

	endEv := sessionstore.Event{
		Type:          sessionstore.EventTurnEnded,
		SessionID:     snap.SessionID,
		AppID:         snap.AppID,
		UserID:        snap.UserID,
		CorrelationID: stale,
		Turn: &sessionstore.TurnPayload{
			TurnID: stale,
			Status: "errored",
			Reason: RecoveryReason,
		},
	}
	if _, err := sink.AppendDurable(ctx, endEv); err != nil {
		return 0, fmt.Errorf("turn.recovery: emit ended: %w", err)
	}
	return 1, nil
}
