//go:build live

package runtime_test

import (
	"context"
	"strings"
	"testing"
	"time"

	dgruntime "github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

func TestLiveAbort_StreamingTurnStopsAndSavesPartial(t *testing.T) {
	f := liveSetup(t)
	f.engine.Streaming = true

	f.injectUser(t, "Write a long, detailed essay of at least 400 words about the "+
		"history and engineering of the Eiffel Tower. Put exactly one sentence per line.")

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := f.engine.Run(ctx, dgruntime.TurnInput{
			AppID:     "live-app",
			SessionID: "live-sess",
			UserID:    "test-user",
			UserJWT:   f.userJWT,
		})
		done <- err
	}()

	deadline := time.Now().Add(40 * time.Second)
	for f.session.countType(sessionstore.EventAssistantDelta) < 5 && time.Now().Before(deadline) {
		select {
		case err := <-done:
			t.Fatalf("turn finished before we could abort mid-stream (err=%v) — model too fast or not streaming", err)
		default:
			time.Sleep(20 * time.Millisecond)
		}
	}
	deltasAtAbort := f.session.countType(sessionstore.EventAssistantDelta)
	if deltasAtAbort < 5 {
		t.Skipf("model did not stream enough before timeout (%d deltas) — cannot test mid-stream abort", deltasAtAbort)
	}
	t.Logf("aborting after %d streamed deltas", deltasAtAbort)

	cancel()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("aborted turn must return an error")
		}
		t.Logf("turn unwound with: %v", err)
	case <-time.After(20 * time.Second):
		t.Fatal("turn did not stop within 20s of abort — streaming was not interrupted")
	}

	settled := f.session.countType(sessionstore.EventAssistantDelta)
	time.Sleep(750 * time.Millisecond)
	if after := f.session.countType(sessionstore.EventAssistantDelta); after != settled {
		t.Errorf("deltas kept arriving after abort (%d -> %d) — stream not cut", settled, after)
	}

	partial := f.session.lastAssistantTextOf("live-sess")
	if strings.TrimSpace(partial) == "" {
		t.Fatal("partial streamed answer was not saved on abort")
	}
	t.Logf("partial answer saved (%d chars)", len(partial))

	if !f.session.hasTurnStatus("interrupted") {
		t.Error("turn must close with status=interrupted after abort")
	}
}
