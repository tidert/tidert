package server

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestAppsList_ChannelFlag(t *testing.T) {
	h := newAppMgrHarness(t)
	if code, out := h.do(t, "POST", "/api/apps/install", "alice", map[string]any{"source": h.srcDir}); code != http.StatusOK {
		t.Fatalf("install chat: %d %v", code, out)
	}

	dir := filepath.Join(t.TempDir(), "team-x")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	yaml := "app:\n" +
		"  app_id: team-x\n" +
		"  name: Team X\n" +
		"  version: \"1.0.0\"\n" +
		"\n" +
		"channel:\n" +
		"  entry: chat\n" +
		"  members:\n" +
		"    - handle: chat\n" +
		"      app_id: chat\n"
	if err := os.WriteFile(filepath.Join(dir, "app.yaml"), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out := h.do(t, "POST", "/api/apps/install", "alice", map[string]any{"source": dir}); code != http.StatusOK {
		t.Fatalf("install channel app: %d %v", code, out)
	}

	code, list := h.do(t, "GET", "/api/apps", "alice", nil)
	if code != http.StatusOK {
		t.Fatalf("list: %d", code)
	}
	flags := map[string]any{}
	raw, _ := list["apps"].([]any)
	for _, item := range raw {
		m, _ := item.(map[string]any)
		if id, _ := m["app_id"].(string); id != "" {
			flags[id] = m["channel"]
		}
	}
	if flags["team-x"] != true {
		t.Fatalf("channel app must be flagged channel=true, got %v (all: %v)", flags["team-x"], flags)
	}
	if flags["chat"] != false {
		t.Fatalf("regular app must be flagged channel=false, got %v", flags["chat"])
	}
}
