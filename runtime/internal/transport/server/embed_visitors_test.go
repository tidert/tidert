package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/config"
)

func TestEmbedVisitors_TheAgentOwnerReadsItsVisitorsConversationsAndNobodyElse(t *testing.T) {
	h, _ := teamChannelHarness(t)
	h.mux.Group(func(r chi.Router) {
		r.Use(authMiddleware)
		r.Get("/api/apps/{app_id}/visitors", h.daemon.listVisitorSessions)
		r.Get("/api/apps/{app_id}/sessions/{session_id}", h.daemon.getSession)
		r.Get("/api/apps/{app_id}/sessions/{session_id}/history", h.daemon.getHistory)
		r.Get("/api/apps/{app_id}/sessions/{session_id}/events", h.daemon.getEvents)
		r.Post("/api/apps/{app_id}/sessions/{session_id}/messages", h.daemon.postMessage)
	})
	rememberEmbedUser(&embedUser{User: "eu_anna", Owner: "alice", App: "chat", Key: "k1", Connectors: "owner"})
	rememberEmbedUser(&embedUser{User: "eu_tom", Owner: "alice", App: "chat", Key: "k1", Connectors: "owner"})

	bus := h.daemon.sessionStore
	open := func(who string) string {
		code, sess := h.do(t, "POST", "/api/apps/chat/sessions", who, map[string]any{})
		sid, _ := sess["session_id"].(string)
		if code != http.StatusCreated || sid == "" {
			t.Fatalf("%s opens a conversation: %d %v", who, code, sess)
		}
		if _, err := bus.AppendDurable(context.Background(), sessionstore.Event{Type: sessionstore.EventUserMessage, SessionID: sid, AppID: "chat", UserID: who, Message: &sessionstore.MessagePayload{Role: "user", Content: "Bonjour"}}); err != nil {
			t.Fatal(err)
		}
		if err := bus.SyncMetaToDisk(sid); err != nil {
			t.Fatal(err)
		}
		return sid
	}
	sid := open("eu_anna")
	open("eu_tom")
	open("alice")

	code, out := h.do(t, "GET", "/api/apps/chat/visitors", "alice", nil)
	if visitors, _ := out["visitors"].([]any); code != 200 || len(visitors) != 2 {
		t.Fatalf("the owner sees each visitor once, never their own sessions: %d %v", code, out)
	}
	code, out = h.do(t, "GET", "/api/apps/chat/visitors?user=eu_anna", "alice", nil)
	if sessions, _ := out["sessions"].([]any); code != 200 || len(sessions) != 1 || sessions[0].(map[string]any)["session_id"] != sid {
		t.Fatalf("the owner lists one visitor's conversations: %d %v", code, out)
	}
	for _, who := range []string{"bob", "eu_anna", "eu_tom"} {
		if code, _ := h.do(t, "GET", "/api/apps/chat/visitors", who, nil); code != http.StatusForbidden {
			t.Errorf("%s must not list the visitors: %d", who, code)
		}
	}

	for _, path := range []string{"/api/apps/chat/sessions/" + sid, "/api/apps/chat/sessions/" + sid + "/history", "/api/apps/chat/sessions/" + sid + "/events"} {
		if code, out := h.do(t, "GET", path, "alice", nil); code != 200 {
			t.Errorf("the owner reads %s: %d %v", path, code, out)
		}
		for _, who := range []string{"bob", "eu_tom"} {
			if code, _ := h.do(t, "GET", path, who, nil); code != http.StatusForbidden {
				t.Errorf("%s must not read %s: %d", who, path, code)
			}
		}
	}
	if code, _ := h.do(t, "POST", "/api/apps/chat/sessions/"+sid+"/messages", "alice", map[string]any{"content": "hi"}); code != http.StatusForbidden {
		t.Fatalf("reading a visitor's conversation never lets the owner write into it: %d", code)
	}
}

func TestEmbedVisitors_AVisitorListsOnlyItsOwnAgent(t *testing.T) {
	h, _ := teamChannelHarness(t)
	visitor := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-User-ID") == "eu_anna" {
				r = r.WithContext(withClaims(r.Context(), visitorClaims("eu_anna", "alice", "chat", "owner")))
			}
			next.ServeHTTP(w, r)
		})
	}
	h.mux.Group(func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(visitor)
		r.Get("/api/visitor-apps", h.daemon.listApps)
	})
	rememberEmbedUser(&embedUser{User: "eu_anna", Owner: "alice", App: "chat", Key: "k1", Connectors: "owner"})

	listed := func(who string) []string {
		code, out := h.do(t, "GET", "/api/visitor-apps", who, nil)
		if code != 200 {
			t.Fatalf("%s lists apps: %d %v", who, code, out)
		}
		var ids []string
		apps, _ := out["apps"].([]any)
		for _, a := range apps {
			ids = append(ids, a.(map[string]any)["app_id"].(string))
		}
		return ids
	}
	if ids := listed("alice"); len(ids) < 2 {
		t.Fatalf("the owner sees all of their agents: %v", ids)
	}
	if ids := listed("eu_anna"); len(ids) != 1 || ids[0] != "chat" {
		t.Fatalf("a visitor sees its own agent and nothing else: %v", ids)
	}
}

func TestEmbedVisitors_AManifestNeverHandsOutPromptsOrSecretsToAVisitor(t *testing.T) {
	h, _ := teamChannelHarness(t)
	visitor := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-User-ID") == "eu_anna" {
				r = r.WithContext(withClaims(r.Context(), visitorClaims("eu_anna", "alice", "chat", "owner")))
			}
			next.ServeHTTP(w, r)
		})
	}
	h.mux.Group(func(r chi.Router) {
		r.Use(authMiddleware)
		r.Use(visitor)
		r.Get("/api/test/apps/{app_id}/manifest", h.daemon.getManifest)
		r.Get("/api/test/apps", h.daemon.listApps)
	})
	rememberEmbedUser(&embedUser{User: "eu_anna", Owner: "alice", App: "chat", Key: "k1", Connectors: "owner"})

	_, owner := h.do(t, "GET", "/api/test/apps/chat/manifest", "alice", nil)
	raw, _ := json.Marshal(owner)
	if !strings.Contains(string(raw), "sk-test") || !strings.Contains(string(raw), "system_prompt") {
		t.Fatalf("the owner still reads their whole manifest: %s", raw)
	}
	code, seen := h.do(t, "GET", "/api/test/apps/chat/manifest", "eu_anna", nil)
	raw, _ = json.Marshal(seen)
	for _, leak := range []string{"sk-test", "system_prompt", "api_key", "config", "hooks", "credential"} {
		if strings.Contains(string(raw), leak) {
			t.Errorf("a visitor must never see %q in the manifest: %s", leak, raw)
		}
	}
	if code != 200 || !strings.Contains(string(raw), `"app_id":"chat"`) || !strings.Contains(string(raw), `"model":"claude-sonnet-4-6"`) {
		t.Fatalf("a visitor still gets what the chat shows: %d %s", code, raw)
	}

	code, list := h.do(t, "GET", "/api/test/apps", "eu_anna", nil)
	apps, _ := list["apps"].([]any)
	if code != 200 || len(apps) != 1 || apps[0].(map[string]any)["app_id"] != "chat" {
		t.Fatalf("a visitor lists its own agent and nothing else: %d %v", code, list)
	}
	_, all := h.do(t, "GET", "/api/test/apps", "alice", nil)
	if owned, _ := all["apps"].([]any); len(owned) < 2 {
		t.Fatalf("the owner still lists all of their agents: %v", all)
	}
}

func TestRedactManifestSecrets_HidesLiteralSecretsAndKeepsReferences(t *testing.T) {
	in := map[string]any{
		"app":    map[string]any{"author": "FluxRT", "name": "x"},
		"agents": []any{map[string]any{"id": "main", "system_prompt": "You are the secret sauce.", "brain": map[string]any{"model": "gpt-5", "config": map[string]any{"api_key": "sk-live-123", "base_url": "https://api.openai.com/v1"}}}},
		"tools": map[string]any{"modules": map[string]any{
			"channels": map[string]any{"config": map[string]any{"bot_token": "123:abc", "token": "{{secret.TELEGRAM}}", "password": "${DB_PASS}"}},
			"web":      map[string]any{"config": map[string]any{"api_keys": map[string]any{"render_token_env": "CLOUDFLARE_TOKEN"}, "client_secret": "s3cr3t", "max_tokens": 1000}},
		}},
	}
	raw, _ := json.Marshal(redactedManifest(in))
	out := string(raw)
	for _, leak := range []string{"sk-live-123", "123:abc", "s3cr3t", "secret sauce", "system_prompt", "api.openai.com"} {
		if strings.Contains(out, leak) {
			t.Errorf("literal secret %q leaked: %s", leak, out)
		}
	}
	for _, gone := range []string{"{{secret.TELEGRAM}}", "${DB_PASS}", "CLOUDFLARE_TOKEN", "max_tokens"} {
		if strings.Contains(out, gone) {
			t.Errorf("a module's own settings are not shown to someone who does not own the app: %q in %s", gone, out)
		}
	}
	for _, kept := range []string{`"author":"FluxRT"`, `"model":"gpt-5"`, `"channels":{}`, `"web":{}`} {
		if !strings.Contains(out, kept) {
			t.Errorf("%q should be kept: %s", kept, out)
		}
	}
}

func TestSafeBlobMime_NeverServesAnUploadAsAPage(t *testing.T) {
	for in, want := range map[string]string{
		"image/png": "image/png", "application/pdf": "application/pdf", "audio/webm": "audio/webm", "text/plain; charset=utf-8": "text/plain; charset=utf-8",
		"image/svg+xml": "image/svg+xml", "text/html": "application/octet-stream", "application/xhtml+xml": "application/octet-stream",
		"text/javascript": "application/octet-stream", "TEXT/HTML; charset=utf-8": "application/octet-stream", "": "application/octet-stream",
	} {
		if got := safeBlobMime(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

func TestOwnReturnURL_AConnectOnlyEverComesBackToFluxRT(t *testing.T) {
	d := &Daemon{cfg: &config.Config{}}
	d.cfg.Server.WebBaseURL = "https://fluxrt.dev"
	d.cfg.Server.PublicBaseURL = "https://api.fluxrt.dev"
	for raw, want := range map[string]bool{
		"https://fluxrt.dev/embed/chat?key=x": true, "https://app.fluxrt.dev/settings": true, "https://api.fluxrt.dev/x": true,
		"http://localhost:3000/studio": true, "https://evil.com/phish": false, "https://fluxrt.dev.evil.com/": false,
		"https://evilfluxrt.dev/": false, "http://fluxrt.dev/": false, "javascript:alert(1)": false, "//evil.com": false,
		"https://user@evil.com": false, "https://fluxrt.dev@evil.com/": false,
	} {
		if got := d.ownReturnURL(raw); got != want {
			t.Errorf("%s -> %v, want %v", raw, got, want)
		}
	}
}
