package server

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestCreateSession_ChannelConversationsShareOneFolder(t *testing.T) {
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
	workdirOf := func(out map[string]any) string {
		if s, _ := out["workdir"].(string); s != "" {
			return s
		}
		if data, ok := out["data"].(map[string]any); ok {
			s, _ := data["workdir"].(string)
			return s
		}
		return ""
	}

	_, first := h.do(t, "POST", "/api/apps/team-x/sessions", "alice", map[string]any{})
	wd := workdirOf(first)
	if wd == "" {
		t.Fatalf("first channel conversation has no folder: %v", first)
	}
	if err := os.WriteFile(filepath.Join(wd, "plan.md"), []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, second := h.do(t, "POST", "/api/apps/team-x/sessions", "alice", map[string]any{})
	if got := workdirOf(second); got != wd {
		t.Fatalf("a new conversation in the same channel must work in the channel folder %q, got %q", wd, got)
	}
	if _, err := os.Stat(filepath.Join(workdirOf(second), "plan.md")); err != nil {
		t.Fatalf("the second conversation must see the first one's file: %v", err)
	}

	_, soloA := h.do(t, "POST", "/api/apps/chat/sessions", "alice", map[string]any{})
	_, soloB := h.do(t, "POST", "/api/apps/chat/sessions", "alice", map[string]any{})
	if a, b := workdirOf(soloA), workdirOf(soloB); a == "" || a == b {
		t.Fatalf("one-to-one conversations keep a folder each, got %q and %q", a, b)
	}
}
