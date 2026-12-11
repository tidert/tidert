package server

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
)

type familyFixture struct {
	d     *Daemon
	bus   *sessionstore.Bus
	root  string
	child string
	other string
	ts    int64
}

func newFamilyFixture(t *testing.T) (*familyFixture, func()) {
	t.Helper()
	_, bus, _, paths, cleanup := setupBridge(t)
	d := signingTestDaemon()
	d.sessionStore, d.sessionPaths = bus, paths
	d.logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	f := &familyFixture{d: d, bus: bus, root: "conv-fam-0001", other: "conv-fam-0002", ts: time.Now().Add(-time.Hour).UnixNano()}
	f.child = f.root + sessionstore.SubAgentSep + "writer#0a1b2c3d4e"
	return f, cleanup
}

func (f *familyFixture) add(t *testing.T, ev sessionstore.Event) uint64 {
	t.Helper()
	f.ts += int64(time.Millisecond)
	ev.TsUnixNano, ev.AppID, ev.UserID = f.ts, "shop", "ada"
	seq, err := f.bus.AppendDurable(context.Background(), ev)
	if err != nil {
		t.Fatal(err)
	}
	return seq
}

func (f *familyFixture) turnWithAWriter(t *testing.T) {
	t.Helper()
	f.add(t, sessionstore.Event{Type: sessionstore.EventSessionStarted, SessionID: f.root})
	f.add(t, sessionstore.Event{Type: sessionstore.EventSessionStarted, SessionID: f.other})
	f.add(t, sessionstore.Event{Type: sessionstore.EventUserMessage, SessionID: f.root, Message: &sessionstore.MessagePayload{Role: "user", Content: "Reply to Lena"}})
	f.add(t, sessionstore.Event{Type: sessionstore.EventAgentSpawn, SessionID: f.root, Agent: &sessionstore.AgentPayload{RunID: "writer#0a1b2c3d4e", Kind: "writer", ChildSessionID: f.child, Status: "running", Task: "Reply to Lena"}})
	f.add(t, sessionstore.Event{Type: sessionstore.EventSessionStarted, SessionID: f.child})
	f.add(t, sessionstore.Event{Type: sessionstore.EventAssistantMessage, SessionID: f.child, Message: &sessionstore.MessagePayload{Role: "assistant", Content: "Draft stored for Lena"}})
	f.add(t, sessionstore.Event{Type: sessionstore.EventUserMessage, SessionID: f.other, Message: &sessionstore.MessagePayload{Role: "user", Content: "another conversation"}})
	f.add(t, sessionstore.Event{Type: sessionstore.EventAgentResult, SessionID: f.root, Agent: &sessionstore.AgentPayload{RunID: "writer#0a1b2c3d4e", Kind: "writer", ChildSessionID: f.child, Status: "completed"}})
}

func (f *familyFixture) stream(t *testing.T, query string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		since := parseUint64Query(r, "since", 0)
		if q.Get("agents") == "all" {
			f.d.v1StreamFamily(w, r, f.root, since, q.Get("until") == "settled")
			return
		}
		f.d.v1StreamEvents(w, r, f.root, since, q.Get("until") == "settled")
	}))
	defer srv.Close()
	done := make(chan string, 1)
	go func() {
		res, err := http.Get(srv.URL + "?" + query)
		if err != nil {
			done <- err.Error()
			return
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		done <- string(body)
	}()
	select {
	case body := <-done:
		return body
	case <-time.After(10 * time.Second):
		t.Fatalf("the stream %q did not end", query)
		return ""
	}
}

func TestV1FamilyEvents_ASubAgentsWorkComesBeforeTheTurnEndsAndIsLabelled(t *testing.T) {
	f, cleanup := newFamilyFixture(t)
	defer cleanup()
	f.turnWithAWriter(t)
	f.add(t, sessionstore.Event{Type: sessionstore.EventTurnEnded, SessionID: f.root, Turn: &sessionstore.TurnPayload{TurnID: "t1", Status: "completed"}})

	body := f.stream(t, "agents=all&until=settled")
	draft := strings.Index(body, "Draft stored for Lena")
	end := strings.Index(body, "event: turn.ended")
	if draft < 0 || end < 0 || draft > end {
		t.Fatalf("the writer's message must come before the turn ends:\n%s", body)
	}
	block := body[strings.LastIndex(body[:draft], "event: "):draft]
	if strings.Contains(block, "id: ") {
		t.Fatalf("a sub-agent's event carries no resume id:\n%s", block)
	}
	if !strings.Contains(body, `"conversation":"`+v1PublicID(f.child)+`"`) || !strings.Contains(body, `"path":["writer#0a1b2c3d4e"]`) {
		t.Fatalf("the writer's events name its conversation and path:\n%s", body)
	}
	if strings.Contains(body, "another conversation") {
		t.Fatalf("another conversation of the same user leaked into the stream:\n%s", body)
	}
	if plain := f.stream(t, "until=settled"); strings.Contains(plain, "Draft stored for Lena") {
		t.Fatalf("without agents=all the stream carries only the conversation's own events:\n%s", plain)
	}
}

func TestV1FamilyEvents_ASubAgentsLiveEventsArriveOnTheOneStream(t *testing.T) {
	f, cleanup := newFamilyFixture(t)
	defer cleanup()
	f.turnWithAWriter(t)
	st, _ := f.bus.State(f.root)
	st.RLock()
	since := st.LastSeq
	st.RUnlock()

	got := make(chan string, 1)
	go func() { got <- f.stream(t, "agents=all&until=settled&since="+strconv.FormatUint(since, 10)) }()
	time.Sleep(300 * time.Millisecond)
	f.add(t, sessionstore.Event{Type: sessionstore.EventAssistantMessage, SessionID: f.child, Message: &sessionstore.MessagePayload{Role: "assistant", Content: "Second draft stored"}})
	f.add(t, sessionstore.Event{Type: sessionstore.EventTurnEnded, SessionID: f.root, Turn: &sessionstore.TurnPayload{TurnID: "t1", Status: "completed"}})
	body := <-got
	if strings.Count(body, "Second draft stored") != 1 || !strings.Contains(body, "event: turn.ended") {
		t.Fatalf("the live sub-agent event must arrive once, then the turn end:\n%s", body)
	}
	if strings.Contains(body, "Reply to Lena") {
		t.Fatalf("events before since were replayed again:\n%s", body)
	}
}

func TestV1Events_AReconnectingClientResumesFromLastEventID(t *testing.T) {
	cases := []struct {
		query, header string
		want          uint64
	}{
		{"", "7", 7},
		{"since=3", "7", 3},
		{"", "", 0},
		{"", "not-a-number", 0},
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "/v1/conversations/x/events?"+c.query, nil)
		if c.header != "" {
			r.Header.Set("Last-Event-ID", c.header)
		}
		if got := v1Since(r); got != c.want {
			t.Fatalf("query %q, Last-Event-ID %q: since %d, want %d", c.query, c.header, got, c.want)
		}
	}
}
