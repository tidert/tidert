package server

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/background"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/context/meta"
)

func TestE2E_BackgroundRealtimeAndProactiveWake(t *testing.T) {
	h := newAPIHarness(t)

	var woke atomic.Int32
	var wokeSession atomic.Value
	runner := newSessionRunner(func(_ context.Context, in runtime.TurnInput) error {
		wokeSession.Store(in.SessionID)
		woke.Add(1)
		return nil
	}, time.Minute, testLogger())

	mgr := background.New()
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

	tid, err := mgr.Launch(context.Background(), meta.LaunchRequest{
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
