package server

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

func teamChannelHarness(t *testing.T) (*appMgrHarness, string) {
	t.Helper()
	h := newTeamsTestHarness(t)
	if code, out := h.do(t, "POST", "/api/apps/install", "alice", map[string]any{"source": h.srcDir}); code != http.StatusOK {
		t.Fatalf("install chat: %d %v", code, out)
	}
	dir := filepath.Join(t.TempDir(), "team-x")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	yaml := "app:\n  app_id: team-x\n  name: Launch\n  version: \"1.0.0\"\n\nchannel:\n  entry: chat\n  members:\n    - handle: chat\n      app_id: chat\n    - handle: helper\n      app_id: chat\n"
	if err := os.WriteFile(filepath.Join(dir, "app.yaml"), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out := h.do(t, "POST", "/api/apps/install", "alice", map[string]any{"source": dir}); code != http.StatusOK {
		t.Fatalf("install channel: %d %v", code, out)
	}
	code, sess := h.do(t, "POST", "/api/apps/team-x/sessions", "alice", map[string]any{})
	if code != http.StatusCreated && code != http.StatusOK {
		t.Fatalf("create channel session: %d %v", code, sess)
	}
	sid, _ := sess["session_id"].(string)
	if sid == "" {
		if data, ok := sess["data"].(map[string]any); ok {
			sid, _ = data["session_id"].(string)
		}
	}
	if err := h.daemon.gdb.AutoMigrate(&models.ChannelMemberSession{}, &models.SessionIdentity{}); err != nil {
		t.Fatal(err)
	}
	for _, m := range []struct{ handle, session string }{{"chat", "lead-1"}, {"helper", "helper-1"}} {
		if err := h.daemon.gdb.Create(&models.ChannelMemberSession{
			ChannelSession: sid, Handle: m.handle, Principal: "alice", MemberApp: "chat", MemberSession: m.session, CreatedAt: time.Now().UTC(),
		}).Error; err != nil {
			t.Fatal(err)
		}
	}
	return h, sid
}

func withPrincipal(p *v1Principal, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), v1PrincipalKey, p)))
	})
}

func connectedApp(scope string, agents ...string) *v1Principal {
	list := make([]any, 0, len(agents))
	for _, a := range agents {
		list = append(list, a)
	}
	return &v1Principal{Kind: v1Account, Account: "ada", bearer: "delegated", Claims: &VerifierClaims{UserID: "ada", Raw: map[string]any{
		"act": map[string]any{"sub": "https://mcp.tidert.dev"}, "agents": list, "scope": scope, "grant": "grant-1",
	}}}
}

func asAccount(p *v1Principal, user string) *v1Principal {
	p.Account = user
	p.Claims.UserID = user
	return p
}

func channelMessages(t *testing.T, d *Daemon, sid string) []sessionstore.Event {
	t.Helper()
	res, err := sessionstore.ReadJSONL(d.sessionPaths.EventsFile(sid), sessionstore.JSONLBestEffort, "")
	if err != nil {
		t.Fatal(err)
	}
	var out []sessionstore.Event
	for _, ev := range res.Events {
		if ev.Type == sessionstore.EventUserMessage && ev.Message != nil {
			out = append(out, ev)
		}
	}
	return out
}

func appsCatalogDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "..", "..", "apps"))
	if err != nil {
		t.Fatal(err)
	}
	return dir
}
