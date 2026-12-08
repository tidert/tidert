package server

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/agentrun"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

func TestQueueIntegration_DequeueDrainsTheRow(t *testing.T) {
	d, done := newQueueTestDaemon(t)
	defer done()

	release := make(chan struct{})
	firstRunning := make(chan struct{})
	var once sync.Once
	runner := newSessionRunner(func(_ context.Context, in agentrun.TurnInput) error {
		if in.ClientMessageID == "first" {
			once.Do(func() { close(firstRunning) })
			<-release
		}
		return nil
	}, time.Minute, d.logger)
	runner.queuedHook = d.onTurnQueued
	runner.dequeuedHook = d.onTurnDequeued
	d.sessionRunner = runner

	const sid = "s1"
	appendUser := func(cid, msg string) func() (uint64, error) {
		return func() (uint64, error) {
			return d.sessionStore.AppendDurable(context.Background(), sessionstore.Event{
				Type:      sessionstore.EventUserMessage,
				SessionID: sid,
				AppID:     "app",
				Message: &sessionstore.MessagePayload{
					Role: "user", Content: msg, ClientMessageID: cid,
				},
			})
		}
	}

	_, _, _, err := runner.SubmitUserTurn(
		agentrun.TurnInput{AppID: "app", SessionID: sid, ClientMessageID: "first", Message: "un"},
		appendUser("first", "un"))
	if err != nil {
		t.Fatalf("first submit: %v", err)
	}
	<-firstRunning

	queued, _, _, err := runner.SubmitUserTurn(
		agentrun.TurnInput{AppID: "app", SessionID: sid, ClientMessageID: "second", Message: "deux"},
		appendUser("second", "deux"))
	if err != nil || !queued {
		t.Fatalf("second submit: queued=%v err=%v", queued, err)
	}

	waitQueueLen(t, d, sid, 1, "second is queued")

	close(release)
	waitQueueLen(t, d, sid, 0, "second left the queue at dequeue")
}

func waitQueueLen(t *testing.T, d *Daemon, sid string, want int, what string) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		st, err := d.sessionStore.State(sid)
		if err == nil && st != nil {
			st.RLock()
			n := len(st.Queue)
			st.RUnlock()
			if n == want {
				return
			}
		}
		select {
		case <-deadline:
			st, _ := d.sessionStore.State(sid)
			st.RLock()
			q := append([]sessionstore.QueueEntry(nil), st.Queue...)
			st.RUnlock()
			t.Fatalf("%s: queue len != %d, got %+v", what, want, q)
		case <-time.After(5 * time.Millisecond):
		}
	}
}
