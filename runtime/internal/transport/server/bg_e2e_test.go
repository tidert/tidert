package server

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/pkg/harness"

	"github.com/tidert/tidert/runtime/internal/application/bgtask"
	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
)

func TestE2E_BackgroundRealtimeAndProactiveWake(t *testing.T) {
	h := newAPIHarness(t)

	var woke atomic.Int32
	var wokeSession atomic.Value
	runner := newSessionRunner(func(_ context.Context, in harness.TurnInput) error {
		wokeSession.Store(in.SessionID)
		woke.Add(1)
		return nil
	}, time.Minute, testLogger())

	mgr := bgtask.New()
	mgr.AttachDispatcher(bgInstantDispatcher{})
	mgr.AttachSink(h.bus)
	mgr.AttachWaker(runner)

	code, body := h.do(t, "POST", "/api/apps/app-1/sessions", "user-A", `{"title":"t"}`)
	if code != 201 {
		t.Fatalf("create session: %d %s", code, body)
	}
	var created map[string]any
	decodeBody(t, body, &created)
	sid := created["session_id"].(string)

	tid, err := mgr.Launch(context.Background(), harness.LaunchRequest{
		SessionID: sid, AppID: "app-1", UserID: "user-A", Tool: "database.sql",
	})
	if err != nil {
		t.Fatalf("launch: %v", err)
	}

	room := "session:" + sid
	var sawRunning, sawCompleted bool
	waitUntil(t, func() bool {
		sawRunning, sawCompleted = false, false
		for _, e := range h.rt.recordedEmits() {
			if e.Room != room || e.Event != "event" {
				continue
			}
			env, ok := e.Data.(sessionstore.SocketEnvelope)
			if !ok || env.Type != string(sessionstore.EventBackgroundTask) {
				continue
			}
			p, ok := env.Payload.(*sessionstore.BackgroundTaskPayload)
			if !ok || p.TaskID != tid {
				continue
			}
			switch p.State {
			case "running":
				sawRunning = true
			case "completed":
				sawCompleted = true
			}
		}
		return sawRunning && sawCompleted
	}, "running + completed pushed to session room with payload")

	waitUntil(t, func() bool { return woke.Load() >= 1 }, "proactive wake fired")
	if got, _ := wokeSession.Load().(string); got != sid {
		t.Errorf("proactive turn ran for %q, want %q", got, sid)
	}
}

func TestE2E_BackgroundNotificationDrainedMidTurnDoesNotRelaunchTurn(t *testing.T) {
	mgr := bgtask.New()
	mgr.AttachDispatcher(bgInstantDispatcher{})

	turnStarted := make(chan struct{})
	allowFinish := make(chan struct{})
	var turns atomic.Int32

	runner := newSessionRunner(func(_ context.Context, in harness.TurnInput) error {
		n := turns.Add(1)
		if n == 1 {
			close(turnStarted)
			<-allowFinish
			// Simulate mid-turn drain (iter > 0) consuming all background notifications before the turn returns.
			_ = mgr.DrainNotifications(in.SessionID)
		}
		return nil
	}, time.Minute, testLogger())
	runner.wakeHasWork = mgr.HasPendingNotifications
	mgr.AttachWaker(runner)

	const sid = "sess-no-relaunch"
	_, _, _, err := runner.SubmitUserTurn(
		harness.TurnInput{AppID: "app-1", SessionID: sid, UserID: "user-A"},
		func() (uint64, error) { return 1, nil },
	)
	if err != nil {
		t.Fatalf("SubmitUserTurn: %v", err)
	}
	<-turnStarted

	if _, err := mgr.Launch(context.Background(), harness.LaunchRequest{
		SessionID: sid, AppID: "app-1", UserID: "user-A", Tool: "database.sql",
	}); err != nil {
		t.Fatalf("Launch: %v", err)
	}
	waitUntil(t, func() bool { return mgr.HasPendingNotifications(sid) }, "bg task notification queued during turn 1")

	close(allowFinish)
	waitUntil(t, func() bool { return !runner.IsRunning(sid) }, "runner goes idle after turn 1")
	time.Sleep(60 * time.Millisecond)

	if got := turns.Load(); got != 1 {
		t.Fatalf("expected exactly 1 turn (no post-turn phantom relaunch after mid-turn drain), got %d", got)
	}
}
