package server

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
)

func TestV1AllEvents_AnAccountSeesItsOwnConversationsOnly(t *testing.T) {
	_, bus, _, paths, cleanup := setupBridge(t)
	defer cleanup()
	d := signingTestDaemon()
	d.sessionStore, d.sessionPaths = bus, paths
	d.logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx := context.Background()
	add := func(sid, user string, ev sessionstore.Event) {
		ev.SessionID, ev.AppID, ev.UserID = sid, "shop", user
		if _, err := bus.Append(ctx, ev); err != nil {
			t.Error(err)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.v1StreamAll(w, r, "ada", r.URL.Query().Get("deltas") == "true", func(string) bool { return true })
	}))
	defer srv.Close()
	res, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if ct := res.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type %q", ct)
	}
	go func() {
		time.Sleep(100 * time.Millisecond)
		add("conv-bob", "bob", sessionstore.Event{Type: sessionstore.EventTurnEnded, Turn: &sessionstore.TurnPayload{TurnID: "t0", Status: "completed"}})
		add("conv-ada", "ada", sessionstore.Event{Type: sessionstore.EventTurnStarted, Turn: &sessionstore.TurnPayload{TurnID: "t1"}})
		add("conv-ada", "ada", sessionstore.Event{Type: sessionstore.EventAssistantDelta, Message: &sessionstore.MessagePayload{Role: "assistant", Parts: []sessionstore.MessagePart{{Type: "text", Text: "Hi"}}}})
		add("conv-ada", "ada", sessionstore.Event{Type: sessionstore.EventTurnEnded, Turn: &sessionstore.TurnPayload{TurnID: "t1", Status: "completed"}})
	}()
	type seen struct {
		kind, conversation, agent string
	}
	var got []seen
	sc := bufio.NewScanner(res.Body)
	kind := ""
	deadline := time.After(5 * time.Second)
	lines := make(chan string)
	go func() {
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	for len(got) < 2 {
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatalf("stream ended early: %v", got)
			}
			if v, ok := strings.CutPrefix(line, "event: "); ok {
				kind = v
			}
			if v, ok := strings.CutPrefix(line, "data: "); ok {
				var e struct{ Conversation, Agent string }
				_ = json.Unmarshal([]byte(v), &e)
				got = append(got, seen{kind, e.Conversation, e.Agent})
			}
		case <-deadline:
			t.Fatalf("got %v", got)
		}
	}
	want := []seen{{"turn.started", "conv-ada", "shop"}, {"turn.ended", "conv-ada", "shop"}}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v (no other account's event, no text delta unless asked)", got, want)
		}
	}
}

func TestV1AllEvents_CarriesEventsWrittenWithoutTheirOwner(t *testing.T) {
	_, bus, _, paths, cleanup := setupBridge(t)
	defer cleanup()
	d := signingTestDaemon()
	d.sessionStore, d.sessionPaths = bus, paths
	d.logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx := context.Background()
	if _, err := bus.Append(ctx, sessionstore.Event{Type: sessionstore.EventSessionStarted, SessionID: "conv-ada", AppID: "shop", UserID: "ada"}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.v1StreamAll(w, r, "ada", false, func(string) bool { return true })
	}))
	defer srv.Close()
	res, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	go func() {
		time.Sleep(100 * time.Millisecond)
		_, _ = bus.Append(ctx, sessionstore.Event{Type: sessionstore.EventTurnEnded, SessionID: "conv-ada", AppID: "shop", Turn: &sessionstore.TurnPayload{TurnID: "t1", Status: "completed"}})
	}()
	got := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(res.Body)
		for sc.Scan() {
			if v, ok := strings.CutPrefix(sc.Text(), "event: "); ok {
				got <- v
				return
			}
		}
	}()
	select {
	case kind := <-got:
		if kind != "turn.ended" {
			t.Fatalf("first event %q, want turn.ended", kind)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("an event of ada's conversation written without a user id never reached her stream")
	}
}
