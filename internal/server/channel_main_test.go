package server

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestChannelMain_AChannelKeepsOneConversation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	h := newTeamsTestHarness(t)
	if code, out := h.do(t, "POST", "/api/apps/install", "alice", map[string]any{"source": h.srcDir}); code != http.StatusOK {
		t.Fatalf("install chat: %d %v", code, out)
	}
	dir := filepath.Join(t.TempDir(), "team-x")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	installChannelWithRole(t, h, dir, "1.0.0", "r")
	h.mux.With(authMiddleware).Get("/api/apps/{app_id}/channel/main", h.daemon.getChannelMain)
	field := func(out map[string]any, k string) any {
		if v, ok := out[k]; ok {
			return v
		}
		if data, ok := out["data"].(map[string]any); ok {
			return data[k]
		}
		return nil
	}

	_, first := h.do(t, "POST", "/api/apps/team-x/sessions", "alice", map[string]any{})
	main, _ := field(first, "session_id").(string)
	if main == "" {
		t.Fatalf("first conversation: %v", first)
	}
	code, again := h.do(t, "POST", "/api/apps/team-x/sessions", "alice", map[string]any{})
	if code != http.StatusOK || field(again, "session_id") != main || field(again, "reused") != true {
		t.Fatalf("a channel must reuse its conversation instead of starting a second one, got %d %v", code, again)
	}
	_, thread := h.do(t, "POST", "/api/apps/team-x/sessions", "alice", map[string]any{"thread_of": main, "title": "[thread:" + main + ":1] x"})
	if sid, _ := field(thread, "session_id").(string); sid == "" || sid == main {
		t.Fatalf("a thread is its own conversation, got %v", thread)
	}
	code, got := h.do(t, "GET", "/api/apps/team-x/channel/main", "alice", nil)
	if code != http.StatusOK || field(got, "session_id") != main {
		t.Fatalf("the channel's main conversation must be %s, got %d %v", main, code, got)
	}

	_, a := h.do(t, "POST", "/api/apps/chat/sessions", "alice", map[string]any{})
	_, b := h.do(t, "POST", "/api/apps/chat/sessions", "alice", map[string]any{})
	if field(a, "session_id") == field(b, "session_id") {
		t.Fatal("a direct agent keeps several conversations")
	}
}
