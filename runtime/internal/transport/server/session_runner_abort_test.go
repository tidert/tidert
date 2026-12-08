package server

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/agentrun"
)

func TestSessionRunner_AStoppedTurnSaysSoEvenWhenTheEngineEndsCleanly(t *testing.T) {
	started := make(chan struct{})
	r := newSessionRunner(func(ctx context.Context, in agentrun.TurnInput) error {
		close(started)
		<-ctx.Done()
		return nil
	}, time.Minute, discardLog())
	ended := make(chan error, 1)
	r.turnEndedHook = func(_, _, _, _ string, turnErr error) { ended <- turnErr }

	r.WakeTurn(agentrun.TurnInput{AppID: "a", SessionID: "s1", UserID: "u"})
	<-started
	if !r.Abort("s1") {
		t.Fatal("the running turn must be abortable")
	}
	select {
	case err := <-ended:
		if !errors.Is(err, errTurnAborted) {
			t.Fatalf("a stop by the user must reach the turn-ended hook as errTurnAborted, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the turn never ended")
	}
}

func TestSessionRunner_ACleanTurnIsNotAStop(t *testing.T) {
	r := newSessionRunner(func(ctx context.Context, in agentrun.TurnInput) error { return nil }, time.Minute, discardLog())
	ended := make(chan error, 1)
	r.turnEndedHook = func(_, _, _, _ string, turnErr error) { ended <- turnErr }
	r.WakeTurn(agentrun.TurnInput{AppID: "a", SessionID: "s2", UserID: "u"})
	select {
	case err := <-ended:
		if err != nil {
			t.Fatalf("a normal turn ends without error, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the turn never ended")
	}
}
