package server

import (
	"net/http"
	"testing"

	"github.com/go-chi/chi/v5"
)

func newReactionsTestHarness(t *testing.T) (*appMgrHarness, string) {
	t.Helper()
	h, sid := newPinsTestHarness(t)
	h.mux.Group(func(r chi.Router) {
		r.Use(authMiddleware)
		r.Get("/api/apps/{app_id}/sessions/{session_id}/reactions", h.daemon.getReactions)
		r.Post("/api/apps/{app_id}/sessions/{session_id}/reactions", h.daemon.postReaction)
	})
	return h, sid
}

func reactionsOf(t *testing.T, out map[string]any) map[string]bool {
	t.Helper()
	got := map[string]bool{}
	raw, _ := out["reactions"].([]any)
	for _, r := range raw {
		m, _ := r.(map[string]any)
		got[m["message_id"].(string)+"|"+m["emoji"].(string)] = true
	}
	return got
}

func TestReactions_AddListRemoveIdempotent(t *testing.T) {
	h, sid := newReactionsTestHarness(t)
	base := "/api/apps/chat/sessions/" + sid + "/reactions"
	for i := 0; i < 2; i++ {
		if code, out := h.do(t, "POST", base, "alice", map[string]any{"message_id": "m1", "emoji": "🎉", "on": true}); code != http.StatusOK {
			t.Fatalf("add: %d %v", code, out)
		}
	}
	h.do(t, "POST", base, "alice", map[string]any{"message_id": "m1", "emoji": "👀", "on": true})
	code, out := h.do(t, "GET", base, "alice", nil)
	got := reactionsOf(t, out)
	if code != http.StatusOK || len(got) != 2 || !got["m1|🎉"] || !got["m1|👀"] {
		t.Fatalf("list after add: %d %v", code, got)
	}
	h.do(t, "POST", base, "alice", map[string]any{"message_id": "m1", "emoji": "🎉", "on": false})
	_, out = h.do(t, "GET", base, "alice", nil)
	got = reactionsOf(t, out)
	if len(got) != 1 || !got["m1|👀"] {
		t.Fatalf("list after remove: %v", got)
	}
}

func TestReactions_ValidationAndOwnership(t *testing.T) {
	h, sid := newReactionsTestHarness(t)
	base := "/api/apps/chat/sessions/" + sid + "/reactions"
	if code, _ := h.do(t, "POST", base, "alice", map[string]any{"message_id": "m1", "emoji": "", "on": true}); code != http.StatusBadRequest {
		t.Fatalf("empty emoji must be rejected, got %d", code)
	}
	if code, _ := h.do(t, "POST", base, "alice", map[string]any{"message_id": "m1", "emoji": "this is not an emoji at all", "on": true}); code != http.StatusBadRequest {
		t.Fatalf("long emoji must be rejected, got %d", code)
	}
	if code, _ := h.do(t, "POST", base, "bob", map[string]any{"message_id": "m1", "emoji": "👍", "on": true}); code == http.StatusOK {
		t.Fatalf("another user must not react in alice's session")
	}
	if code, _ := h.do(t, "GET", base, "bob", nil); code == http.StatusOK {
		t.Fatalf("another user must not read alice's reactions")
	}
}
