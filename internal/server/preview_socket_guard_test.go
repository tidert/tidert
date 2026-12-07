package server

import (
	"context"
	"testing"
)

// Non-regression guard for the public API work: the preview-token socket path
// (embedded app UIs) must keep authenticating exactly as today.
func TestPreviewSocketGuard(t *testing.T) {
	b, _, _, _, cleanup := setupBridge(t)
	defer cleanup()
	b.PreviewValidator = func(app, sess, tok string) bool {
		return app == "app-1" && sess == "s1" && tok == "good"
	}

	md := map[string]any{"preview_token": "good", "session_id": "s1", "app_id": "app-1"}
	if err := b.handleAuth(context.Background(), "", md); err != nil {
		t.Fatalf("valid preview token rejected: %v", err)
	}
	if md["__user_id"] != "preview:s1" || md["__preview_session"] != "s1" || md["__preview_app"] != "app-1" {
		t.Errorf("valid preview token identity = %v / %v / %v", md["__user_id"], md["__preview_session"], md["__preview_app"])
	}

	for name, md := range map[string]map[string]any{
		"wrong token":   {"preview_token": "bad", "session_id": "s1", "app_id": "app-1"},
		"other session": {"preview_token": "good", "session_id": "s2", "app_id": "app-1"},
		"empty session": {"preview_token": "good", "session_id": "", "app_id": "app-1"},
		"other app":     {"preview_token": "good", "session_id": "s1", "app_id": "app-2"},
	} {
		if err := b.handleAuth(context.Background(), "", md); err == nil {
			t.Errorf("%s: preview socket accepted, want rejected", name)
		}
		if _, set := md["__user_id"]; set {
			t.Errorf("%s: rejected preview socket still got an identity", name)
		}
	}
}
