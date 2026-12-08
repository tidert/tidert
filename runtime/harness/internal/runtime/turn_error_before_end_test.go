package runtime_test

import (
	"context"
	"errors"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

func TestFailedTurnRecordsItsErrorBeforeItsEnd(t *testing.T) {
	sess := newProjectingSessions("sess-order")
	e := newEngine(t, &stubApps{app: realDispatchApp()}, sess, &stubLLM{err: errors.New("provider refused: no credit")})
	old := runtime.MaxTurnRetries
	runtime.MaxTurnRetries = 0
	defer func() { runtime.MaxTurnRetries = old }()
	if _, err := e.Run(context.Background(), runtime.TurnInput{AppID: "rt3-app", SessionID: "sess-order", UserID: "u"}); err == nil {
		t.Fatal("expected Run to return the model error")
	}
	errAt, endAt := -1, -1
	for i, ev := range sess.events {
		switch ev.Type {
		case sessionstore.EventError:
			if errAt < 0 {
				errAt = i
			}
		case sessionstore.EventTurnEnded:
			endAt = i
		}
	}
	if errAt < 0 || endAt < 0 {
		t.Fatalf("want an error event and a turn end, got error at %d, end at %d", errAt, endAt)
	}
	if errAt > endAt {
		t.Fatalf("the error event comes after the turn end (error %d, end %d): a client reading until the turn settles never sees why it failed", errAt, endAt)
	}
}
