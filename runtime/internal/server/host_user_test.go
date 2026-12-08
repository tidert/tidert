package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/config"
)

func hostDaemon() *Daemon {
	cfg := &config.Config{}
	cfg.Auth.Issuers = []config.TrustedIssuer{{ID: "myapp", SubjectPrefix: "myapp:", Apps: []string{"myapp-assistant"}}}
	return &Daemon{cfg: cfg}
}

func TestHostUser_SeesTheAppsOfItsHostAndNoOther(t *testing.T) {
	d, ctx := hostDaemon(), context.Background()
	assistant := &appmgr.App{AppID: "myapp-assistant", OwnerUserID: "operator", Visibility: appmgr.VisibilityProduction}
	public := &appmgr.App{AppID: "chat", Visibility: appmgr.VisibilityProduction}
	if !d.appVisible(ctx, assistant, "myapp:anna") || d.appVisible(ctx, public, "myapp:anna") {
		t.Error("a host user sees the host's app only")
	}
	if d.appVisible(ctx, assistant, "bob") || !d.appVisible(ctx, public, "bob") {
		t.Error("the daemon's own users are unchanged")
	}
}

func TestHostUser_StaysOnTheConversationAPI(t *testing.T) {
	d := hostDaemon()
	h := d.hostUserGuard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	status := func(user, method, path string, internal bool) int {
		ctx := withUserID(context.Background(), user)
		if internal {
			ctx = context.WithValue(ctx, v1PrincipalKey, &v1Principal{Kind: v1Account, Account: user})
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, path, nil).WithContext(ctx))
		return rec.Code
	}
	cases := []struct {
		method, path string
		internal     bool
		want         int
	}{
		{"POST", "/v1/conversations", true, 204},
		{"GET", "/v1/conversations/c1/messages", true, 204},
		{"GET", "/v1/agents", true, 204},
		{"GET", "/v1/boards", true, 403},
		{"GET", "/v1/users", true, 403},
		{"GET", "/api/apps", true, 204},
		{"GET", "/api/apps", false, 403},
		{"POST", "/api/apps/myapp-assistant/sessions", true, 204},
		{"POST", "/api/apps/myapp-assistant/sessions", false, 403},
		{"POST", "/api/apps/chat/sessions", true, 403},
		{"POST", "/api/apps/myapp-assistant/mcp/host/oauth-token", false, 204},
		{"DELETE", "/api/apps/myapp-assistant/mcp/host/oauth-token", false, 204},
		{"POST", "/api/apps/chat/mcp/host/oauth-token", false, 403},
		{"POST", "/api/apps/install", false, 403},
		{"POST", "/api/apps/install", true, 403},
		{"PUT", "/api/apps/myapp-assistant/byok", false, 403},
		{"POST", "/api/builder/deploy", false, 403},
		{"GET", "/v1/conversationsX", true, 403},
		// A file for the next message (photos, scanned pages): the conversation API takes it by the hash /v1/files gives.
		{"POST", "/v1/files", true, 204},
		{"POST", "/v1/filesX", true, 403},
	}
	for _, c := range cases {
		if got := status("myapp:anna", c.method, c.path, c.internal); got != c.want {
			t.Errorf("host user %s %s internal=%v: %d, want %d", c.method, c.path, c.internal, got, c.want)
		}
		if got := status("bob", c.method, c.path, c.internal); got != 204 {
			t.Errorf("own user %s %s: %d", c.method, c.path, got)
		}
	}
}
