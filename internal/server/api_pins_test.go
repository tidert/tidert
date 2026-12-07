package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

func newPinsTestHarness(t *testing.T) (*appMgrHarness, string) {
	t.Helper()
	h := newTeamsTestHarness(t)
	h.mux.Group(func(r chi.Router) {
		r.Use(authMiddleware)
		r.Get("/api/apps/{app_id}/sessions/{session_id}/pins", h.daemon.getPins)
		r.Post("/api/apps/{app_id}/sessions/{session_id}/pins", h.daemon.postPin)
	})
	code, out := h.do(t, "POST", "/api/apps/install", "alice", map[string]any{"source": h.srcDir})
	if code != http.StatusOK {
		t.Fatalf("install: %d %v", code, out)
	}
	code, sess := h.do(t, "POST", "/api/apps/chat/sessions", "alice", map[string]any{})
	if code != http.StatusCreated && code != http.StatusOK {
		t.Fatalf("create session: %d %v", code, sess)
	}
	sid, _ := sess["session_id"].(string)
	if sid == "" {
		if data, ok := sess["data"].(map[string]any); ok {
			sid, _ = data["session_id"].(string)
		}
	}
	if sid == "" {
		t.Fatalf("no session id: %v", sess)
	}
	return h, sid
}

func pinsOf(t *testing.T, out map[string]any) []map[string]any {
	t.Helper()
	raw, _ := out["pins"].([]any)
	res := make([]map[string]any, 0, len(raw))
	for _, p := range raw {
		if m, ok := p.(map[string]any); ok {
			res = append(res, m)
		}
	}
	return res
}

func TestPins_PinListUnpinRoundtrip(t *testing.T) {
	h, sid := newPinsTestHarness(t)
	base := "/api/apps/chat/sessions/" + sid + "/pins"

	code, _ := h.do(t, "POST", base, "alice", map[string]any{
		"message_id": "m1", "pinned": true, "text": "ship on friday", "author": "code", "message_ts": "2026-09-23T10:00:00Z",
	})
	if code != http.StatusOK {
		t.Fatalf("pin: %d", code)
	}
	code, _ = h.do(t, "POST", base, "alice", map[string]any{"message_id": "m1", "pinned": true, "text": "ship on friday"})
	if code != http.StatusOK {
		t.Fatalf("re-pin must be idempotent: %d", code)
	}

	code, out := h.do(t, "GET", base, "alice", nil)
	if code != http.StatusOK {
		t.Fatalf("list: %d", code)
	}
	pins := pinsOf(t, out)
	if len(pins) != 1 || pins[0]["message_id"] != "m1" || pins[0]["text"] != "ship on friday" || pins[0]["author"] != "code" {
		t.Fatalf("unexpected pins: %v", out)
	}

	code, _ = h.do(t, "POST", base, "alice", map[string]any{"message_id": "m1", "pinned": false})
	if code != http.StatusOK {
		t.Fatalf("unpin: %d", code)
	}
	_, out = h.do(t, "GET", base, "alice", nil)
	if len(pinsOf(t, out)) != 0 {
		t.Fatalf("pin must be gone after unpin: %v", out)
	}
}

func TestPins_OtherUserCannotReadOrWrite(t *testing.T) {
	h, sid := newPinsTestHarness(t)
	base := "/api/apps/chat/sessions/" + sid + "/pins"

	code, _ := h.do(t, "POST", base, "alice", map[string]any{"message_id": "m1", "pinned": true, "text": "secret"})
	if code != http.StatusOK {
		t.Fatalf("pin: %d", code)
	}
	code, _ = h.do(t, "POST", base, "mallory", map[string]any{"message_id": "m2", "pinned": true, "text": "x"})
	if code == http.StatusOK {
		t.Fatalf("a non-owner must not pin in someone else's session")
	}
	code, out := h.do(t, "GET", base, "mallory", nil)
	if code == http.StatusOK && len(pinsOf(t, out)) > 0 {
		t.Fatalf("a non-owner must not read someone else's pins: %v", out)
	}
}

func TestPins_ValidationAndTruncation(t *testing.T) {
	h, sid := newPinsTestHarness(t)
	base := "/api/apps/chat/sessions/" + sid + "/pins"

	code, _ := h.do(t, "POST", base, "alice", map[string]any{"pinned": true, "text": "no id"})
	if code != http.StatusBadRequest {
		t.Fatalf("missing message_id must be rejected: %d", code)
	}
	long := strings.Repeat("é", maxPinTextRunes+50)
	code, _ = h.do(t, "POST", base, "alice", map[string]any{"message_id": "big", "pinned": true, "text": long})
	if code != http.StatusOK {
		t.Fatalf("pin long text: %d", code)
	}
	_, out := h.do(t, "GET", base, "alice", nil)
	pins := pinsOf(t, out)
	if len(pins) != 1 {
		t.Fatalf("expected one pin: %v", out)
	}
	if got := len([]rune(pins[0]["text"].(string))); got != maxPinTextRunes {
		t.Fatalf("text must be truncated to %d runes, got %d", maxPinTextRunes, got)
	}
}
