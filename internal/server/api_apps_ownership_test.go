package server

import (
	"net/http"
	"testing"
)

func TestAPI_AppLifecycle_NonOwnerBlocked(t *testing.T) {
	h := newAppMgrHarness(t)
	h.daemon.cfg.Auth.Enabled = true

	code, _ := h.do(t, "POST", "/api/apps/install", "alice", map[string]any{"source": h.srcDir})
	if code != http.StatusOK {
		t.Fatalf("alice install: %d", code)
	}

	cases := []struct {
		method, path string
		body         any
	}{
		{"POST", "/api/apps/chat/upgrade", map[string]any{}},
		{"POST", "/api/apps/chat/enable", nil},
		{"POST", "/api/apps/chat/disable", nil},
		{"PUT", "/api/apps/chat/byok", map[string]any{"enabled": true}},
		{"PUT", "/api/apps/chat/display-name", map[string]any{"name": "Hijacked"}},
		{"POST", "/api/apps/chat/reload", nil},
		{"POST", "/api/apps/chat/uninstall", nil},
		{"DELETE", "/api/apps/chat", nil},
	}
	for _, c := range cases {
		code, body := h.do(t, c.method, c.path, "bob", c.body)
		if code != http.StatusForbidden {
			t.Fatalf("bob %s %s: want 403, got %d body=%v", c.method, c.path, code, body)
		}
	}

	// The owner (alice) must still be able to reach these - the gate blocks
	// other users, not the app itself.
	code, body := h.do(t, "PUT", "/api/apps/chat/display-name", "alice", map[string]any{"name": "My Chat"})
	if code != http.StatusOK {
		t.Fatalf("alice display-name: %d body=%v", code, body)
	}
}
