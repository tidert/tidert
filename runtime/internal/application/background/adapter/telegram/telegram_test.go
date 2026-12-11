package telegram

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/background/adapter"
)

type memCursors struct {
	mu sync.Mutex
	m  map[string]string
}

func (c *memCursors) Cursor(_ context.Context, k string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.m[k]
}
func (c *memCursors) SetCursor(_ context.Context, k, v string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m[k] = v
	return nil
}

type fakeTelegram struct {
	mu        sync.Mutex
	updates   []map[string]any
	sentChat  string
	sentText  string
	pollCount int
}

func (f *fakeTelegram) server(t *testing.T) *httptest.Server {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
			f.pollCount++
			offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
			var res []map[string]any
			for _, u := range f.updates {
				if int(u["update_id"].(int)) >= offset {
					res = append(res, u)
				}
			}
			writeJSON(w, map[string]any{"ok": true, "result": res})
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			b, _ := io.ReadAll(r.Body)
			var m map[string]any
			_ = json.Unmarshal(b, &m)
			f.sentChat, _ = m["chat_id"].(string)
			f.sentText, _ = m["text"].(string)
			writeJSON(w, map[string]any{"ok": true, "result": map[string]any{}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func upd(id int, chat int64, text string) map[string]any {
	return map[string]any{
		"update_id": id,
		"message":   map[string]any{"message_id": id, "text": text, "chat": map[string]any{"id": chat}},
	}
}

func TestTelegram_InboundOffsetAndFirstArm(t *testing.T) {
	f := &fakeTelegram{updates: []map[string]any{upd(5, 100, "old1"), upd(6, 100, "old2")}}
	srv := f.server(t)
	cur := &memCursors{m: map[string]string{}}
	a := New([]Provider{{Name: "bot", Token: "T", CursorKey: "k", APIBase: srv.URL}}, cur, nil)
	p := a.order[0]
	p.APIBase = srv.URL

	var got []adapter.Event
	sink := func(_ context.Context, ev adapter.Event) error { got = append(got, ev); return nil }

	a.pollOnce(context.Background(), p, sink)
	if len(got) != 0 {
		t.Fatalf("first arm replayed backlog: %d", len(got))
	}
	if cur.Cursor(context.Background(), "k") != "7" {
		t.Fatalf("cursor after first arm = %q, want 7", cur.Cursor(context.Background(), "k"))
	}

	f.mu.Lock()
	f.updates = append(f.updates, upd(7, 100, "hello bot"))
	f.mu.Unlock()
	a.pollOnce(context.Background(), p, sink)
	if len(got) != 1 || got[0].Message != "hello bot" || got[0].Adapter != "telegram" {
		t.Fatalf("inbound emit wrong: %+v", got)
	}
	if got[0].ReplyRef["chat_id"] != "100" || got[0].ReplyRef["provider"] != "bot" {
		t.Fatalf("reply handle wrong: %+v", got[0].ReplyRef)
	}
	if got[0].DedupKey != "bot:7" {
		t.Fatalf("dedup key = %q", got[0].DedupKey)
	}
	if cur.Cursor(context.Background(), "k") != "8" {
		t.Fatalf("cursor = %q, want 8", cur.Cursor(context.Background(), "k"))
	}

	got = nil
	a.pollOnce(context.Background(), p, sink)
	if len(got) != 0 {
		t.Fatalf("re-poll emitted %d", len(got))
	}
}

func TestTelegram_ArmAfterStart_ActuallyPolls(t *testing.T) {
	f := &fakeTelegram{}
	srv := f.server(t)
	a := New(nil, &memCursors{m: map[string]string{}}, nil)

	var mu sync.Mutex
	var got []adapter.Event
	sink := func(_ context.Context, ev adapter.Event) error {
		mu.Lock()
		got = append(got, ev)
		mu.Unlock()
		return nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = a.Start(ctx, sink) }()

	if err := a.Arm(Provider{AppID: "demo", Name: "bot", Token: "T", CursorKey: "k", APIBase: srv.URL, Interval: 5 * time.Millisecond}); err != nil {
		t.Fatalf("Arm: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		empty := len(got) == 0
		mu.Unlock()
		if empty {
			f.mu.Lock()
			f.updates = []map[string]any{{
				"update_id": 1,
				"message": map[string]any{
					"message_id": 1, "text": "hi from a live-armed trigger",
					"date": time.Now().Unix(),
					"chat": map[string]any{"id": int64(100)},
				},
			}}
			f.mu.Unlock()
		}
		time.Sleep(5 * time.Millisecond)
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n > 0 {
			break
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if len(got) == 0 {
		t.Fatal("a trigger armed after Start() must still receive events - Arm() must actually spawn a poll loop, not just record config")
	}
	if got[0].AppID != "demo" || got[0].Message != "hi from a live-armed trigger" {
		t.Fatalf("event wrong: %+v", got[0])
	}
}

// TestTelegram_ReArm_RestartsLoopWithNewConfig is the exact bug reported
// live: a saved token change on an already-armed provider (e.g. fixing an
// invalid/placeholder token) never took effect until a full process
// restart - the old poll loop kept running forever against the old
// server/token because Arm() only updated the config map, not the running
// goroutine's captured Provider value.
func TestTelegram_ReArm_RestartsLoopWithNewConfig(t *testing.T) {
	oldSrv := &fakeTelegram{}
	old := oldSrv.server(t)
	newSrv := &fakeTelegram{}
	fresh := newSrv.server(t)

	a := New(nil, &memCursors{m: map[string]string{}}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var mu sync.Mutex
	var got []adapter.Event
	sink := func(_ context.Context, ev adapter.Event) error {
		mu.Lock()
		got = append(got, ev)
		mu.Unlock()
		return nil
	}
	go func() { _ = a.Start(ctx, sink) }()

	if err := a.Arm(Provider{AppID: "demo", Name: "bot", Token: "old-token", CursorKey: "k", APIBase: old.URL, Interval: 5 * time.Millisecond}); err != nil {
		t.Fatalf("Arm (first, old token): %v", err)
	}

	// Give the old-token loop time to actually spin up and poll at least
	// once against the old server, mirroring a real invalid-token 404 loop.
	deadline := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(deadline) {
		oldSrv.mu.Lock()
		n := oldSrv.pollCount
		oldSrv.mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	oldSrv.mu.Lock()
	pollsBeforeRearm := oldSrv.pollCount
	oldSrv.mu.Unlock()
	if pollsBeforeRearm == 0 {
		t.Fatal("setup: old-token loop never polled at all")
	}

	// Re-arm with a corrected token/endpoint - simulates the user fixing a
	// bad token in the builder and saving again.
	if err := a.Arm(Provider{AppID: "demo", Name: "bot", Token: "new-token", CursorKey: "k", APIBase: fresh.URL, Interval: 5 * time.Millisecond}); err != nil {
		t.Fatalf("Arm (second, new token): %v", err)
	}

	// The cursor key is shared with the old provider and was never advanced
	// (the old fake server had no updates to hand out), so this is still a
	// "first arm" from the new loop's point of view - give it a recent
	// date or the first-arm backlog filter correctly skips it as stale.
	newSrv.mu.Lock()
	newSrv.updates = []map[string]any{{
		"update_id": 1,
		"message": map[string]any{
			"message_id": 1, "text": "hello from new bot",
			"date": time.Now().Unix(),
			"chat": map[string]any{"id": int64(200)},
		},
	}}
	newSrv.mu.Unlock()

	deadline = time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(got) == 0 {
		t.Fatal("re-arming with a new token/endpoint must restart the poll loop against it - the old loop kept running instead")
	}
	if got[0].Message != "hello from new bot" {
		t.Fatalf("event came from the wrong loop: %+v", got[0])
	}

	// The old loop must have actually stopped, not kept polling the old
	// (now-abandoned) server forever alongside the new one.
	oldSrv.mu.Lock()
	pollsAtCheck := oldSrv.pollCount
	oldSrv.mu.Unlock()
	time.Sleep(100 * time.Millisecond)
	oldSrv.mu.Lock()
	pollsAfter := oldSrv.pollCount
	oldSrv.mu.Unlock()
	if pollsAfter > pollsAtCheck+1 {
		t.Fatalf("old loop kept polling after re-arm: %d -> %d - it was never cancelled", pollsAtCheck, pollsAfter)
	}
}

func TestTelegram_Disarm_ActuallyStopsPolling(t *testing.T) {
	f := &fakeTelegram{}
	srv := f.server(t)
	a := New(nil, &memCursors{m: map[string]string{}}, nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sink := func(context.Context, adapter.Event) error { return nil }
	go func() { _ = a.Start(ctx, sink) }()

	if err := a.Arm(Provider{AppID: "demo", Name: "bot", Token: "T", CursorKey: "k", APIBase: srv.URL, Interval: 5 * time.Millisecond}); err != nil {
		t.Fatalf("Arm: %v", err)
	}

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		f.mu.Lock()
		n := f.pollCount
		f.mu.Unlock()
		if n >= 3 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	if !a.Disarm("bot") {
		t.Fatal("Disarm must report success for an armed provider")
	}
	if a.Disarm("bot") {
		t.Fatal("Disarm must report failure the second time - already disarmed")
	}

	f.mu.Lock()
	countAtDisarm := f.pollCount
	f.mu.Unlock()

	time.Sleep(200 * time.Millisecond)

	f.mu.Lock()
	countAfter := f.pollCount
	f.mu.Unlock()

	if countAfter > countAtDisarm+1 {
		t.Fatalf("polling kept running after Disarm: count went from %d to %d - the goroutine was never actually cancelled", countAtDisarm, countAfter)
	}
}

func TestTelegram_OutboundSend(t *testing.T) {
	f := &fakeTelegram{}
	srv := f.server(t)
	a := New([]Provider{{Name: "bot", Token: "T", CursorKey: "k", APIBase: srv.URL}}, &memCursors{m: map[string]string{}}, nil)

	err := a.Send(context.Background(), map[string]any{"chat_id": "555", "provider": "bot"}, "the answer")
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if f.sentChat != "555" || f.sentText != "the answer" {
		t.Fatalf("sendMessage got chat=%q text=%q", f.sentChat, f.sentText)
	}

	if err := a.Send(context.Background(), map[string]any{"chat_id": "1", "provider": "ghost"}, "x"); err == nil {
		t.Fatal("send to unknown provider should error")
	}
}
