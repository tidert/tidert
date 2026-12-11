package server

import (
	"context"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
)

func TestBridge_JoinSession_CarriesCurrentRetrySnapshot(t *testing.T) {
	bridge, bus, rt, _, cleanup := setupBridge(t)
	defer cleanup()

	bus.Append(context.Background(), sessionstore.Event{
		Type: sessionstore.EventSessionStarted, SessionID: "sess-retry", UserID: "user-X",
		Meta: &sessionstore.MetaPayload{},
	})
	bus.Append(context.Background(), sessionstore.Event{
		Type: sessionstore.EventTurnRetry, SessionID: "sess-retry", UserID: "user-X",
		Retry: &sessionstore.RetryPayload{
			Attempt: 3, Max: 11, Category: "network",
			Message:   "Network error connecting to the AI provider.",
			RetryInMs: 4000, AtUnixMs: 1000,
		},
	})

	bridge.TurnActive = func(sid string) bool { return sid == "sess-retry" }

	c, err := authedClient(rt, "c-retry", "user-X")
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.trigger(context.Background(), "join_session", c,
		map[string]any{"session_id": "sess-retry", "app_id": "app-1"}); err != nil {
		t.Fatal(err)
	}

	waitFor(t, 2*time.Second, func() bool {
		for _, e := range c.recordedEmits() {
			if env, ok := e.Data.(sessionstore.SocketEnvelope); ok && env.Type == "turn_state" {
				return true
			}
		}
		return false
	})

	var found *sessionstore.RetryPayload
	for _, e := range c.recordedEmits() {
		env, ok := e.Data.(sessionstore.SocketEnvelope)
		if !ok || env.Type != "turn_state" {
			continue
		}
		if rp, ok := env.Payload.(*sessionstore.RetryPayload); ok {
			found = rp
		}
	}
	if found == nil {
		t.Fatal("no turn_state event carried a RetryPayload")
	}
	if found.Attempt != 3 || found.Max != 11 || found.Category != "network" {
		t.Errorf("join-sync retry snapshot = %+v", found)
	}
}

func TestBridge_JoinSession_NoRetrySnapshotWhenNotRetrying(t *testing.T) {
	bridge, bus, rt, _, cleanup := setupBridge(t)
	defer cleanup()

	bus.Append(context.Background(), sessionstore.Event{
		Type: sessionstore.EventSessionStarted, SessionID: "sess-clean", UserID: "user-X",
		Meta: &sessionstore.MetaPayload{},
	})
	bridge.TurnActive = func(sid string) bool { return sid == "sess-clean" }

	c, err := authedClient(rt, "c-clean", "user-X")
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.trigger(context.Background(), "join_session", c,
		map[string]any{"session_id": "sess-clean", "app_id": "app-1"}); err != nil {
		t.Fatal(err)
	}

	waitFor(t, 2*time.Second, func() bool {
		for _, e := range c.recordedEmits() {
			if env, ok := e.Data.(sessionstore.SocketEnvelope); ok && env.Type == "turn_state" {
				return true
			}
		}
		return false
	})

	for _, e := range c.recordedEmits() {
		env, ok := e.Data.(sessionstore.SocketEnvelope)
		if !ok || env.Type != "turn_state" {
			continue
		}
		if env.Payload != nil {
			t.Errorf("turn_state payload should be nil when not retrying, got %+v", env.Payload)
		}
	}
}

func TestBridge_JoinSession_RetryClearedAfterTurnStarted(t *testing.T) {
	bridge, bus, rt, _, cleanup := setupBridge(t)
	defer cleanup()

	bus.Append(context.Background(), sessionstore.Event{
		Type: sessionstore.EventSessionStarted, SessionID: "sess-resolved", UserID: "user-X",
		Meta: &sessionstore.MetaPayload{},
	})
	bus.Append(context.Background(), sessionstore.Event{
		Type: sessionstore.EventTurnRetry, SessionID: "sess-resolved", UserID: "user-X",
		Retry: &sessionstore.RetryPayload{Attempt: 2, Max: 11},
	})
	bus.Append(context.Background(), sessionstore.Event{
		Type: sessionstore.EventTurnStarted, SessionID: "sess-resolved", UserID: "user-X",
		Turn: &sessionstore.TurnPayload{TurnID: "t-next"},
	})

	bridge.TurnActive = func(sid string) bool { return sid == "sess-resolved" }

	c, err := authedClient(rt, "c-resolved", "user-X")
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.trigger(context.Background(), "join_session", c,
		map[string]any{"session_id": "sess-resolved", "app_id": "app-1"}); err != nil {
		t.Fatal(err)
	}

	waitFor(t, 2*time.Second, func() bool {
		for _, e := range c.recordedEmits() {
			if env, ok := e.Data.(sessionstore.SocketEnvelope); ok && env.Type == "turn_state" {
				return true
			}
		}
		return false
	})

	for _, e := range c.recordedEmits() {
		env, ok := e.Data.(sessionstore.SocketEnvelope)
		if !ok || env.Type != "turn_state" {
			continue
		}
		if env.Payload != nil {
			t.Errorf("stale retry leaked past a new turn_started: %+v", env.Payload)
		}
	}
}
