package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/connector"
	"github.com/fluxrt/fluxrt/runtime/internal/transport/apihttp"
)

func visitorClaims(user, owner, app, connectors string) *VerifierClaims {
	return &VerifierClaims{UserID: user, Raw: map[string]any{"sub": user, "token_use": "embed_user", "owner": owner, "app": app, "embed_key": "k1", "connectors": connectors}}
}

func guarded(t *testing.T, c *VerifierClaims, method, path string) int {
	t.Helper()
	reached := false
	h := embedUserGuard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached = true }))
	req := httptest.NewRequest(method, path, nil)
	if c != nil {
		req = req.WithContext(withClaims(req.Context(), c))
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if reached {
		return http.StatusOK
	}
	return rec.Code
}

func TestEmbedUser_AVisitorTokenOnlyReachesItsAgentThroughTheChat(t *testing.T) {
	marie := visitorClaims("eu_marie", "owner-1", "support", "visitor")
	for _, ok := range []struct{ method, path string }{
		{"GET", "/api/apps/support"},
		{"GET", "/api/apps/support/sessions"},
		{"POST", "/api/apps/support/sessions"},
		{"POST", "/api/apps/support/sessions/s1/messages"},
		{"GET", "/api/apps/support/sessions/s1/events"},
		{"POST", "/api/apps/support/blobs"},
		{"GET", "/api/connectors"},
		{"GET", "/api/connectors/connect"},
		{"POST", "/api/connectors/disconnect"},
		{"GET", "/api/apps/support/manifest"},
		{"POST", "/api/apps/support/approve"},
		{"GET", "/api/apps/support/skills"},
		{"GET", "/api/apps/support/templates"},
		{"GET", "/api/apps"},
		{"GET", "/api/apps/support/widgets/data/x/stream"},
	} {
		if got := guarded(t, marie, ok.method, ok.path); got != http.StatusOK {
			t.Errorf("%s %s should reach the chat: %d", ok.method, ok.path, got)
		}
	}
	for _, no := range []struct{ method, path string }{
		{"DELETE", "/api/apps/support"},
		{"POST", "/api/apps/support/uninstall"},
		{"GET", "/api/apps/support/secrets"},
		{"GET", "/api/apps/support/secrets/OPENAI"},
		{"GET", "/api/apps/support/channel-secrets"},
		{"GET", "/api/apps/support/credentials/manifest"},
		{"GET", "/api/apps/support/studio/pins"},
		{"GET", "/api/apps/support/diagnostics"},
		{"GET", "/api/apps/support/background-tasks"},
		{"GET", "/api/apps/support/module-settings"},
		{"POST", "/api/apps/support/manifest"},
		{"POST", "/api/apps/other/approve"},
		{"GET", "/api/apps/other/manifest"},
		{"GET", "/api/apps/other/sessions"},
		{"GET", "/api/apps/supporter/sessions"},
		{"GET", "/api/voice/lines"},
		{"GET", "/api/credentials"},
		{"POST", "/api/connectors/associate"},
		{"GET", "/api/sessions"},
		{"GET", "/api/apps/support/sessions/../../other/sessions"},
	} {
		if got := guarded(t, marie, no.method, no.path); got != http.StatusForbidden {
			t.Errorf("%s %s must be refused to a visitor: %d", no.method, no.path, got)
		}
	}
	shared := visitorClaims("eu_paul", "owner-1", "support", "owner")
	if got := guarded(t, shared, "GET", "/api/connectors/connect"); got != http.StatusForbidden {
		t.Errorf("with the owner's shared connectors a visitor never connects an account: %d", got)
	}
	// Listing is allowed but answers empty without asking the Hub (no console
	// error on every load of an app whose project shares the owner's accounts).
	req := httptest.NewRequest("GET", "/api/connectors?app_id=support", nil).WithContext(withUserID(withClaims(context.Background(), shared), "eu_paul"))
	rec := httptest.NewRecorder()
	(&Daemon{}).connectorsList(rec, req)
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"connectors":[]}` {
		t.Errorf("shared connectors: a visitor's list is empty: %d %s", rec.Code, rec.Body.String())
	}
	if got := guarded(t, visitorClaims("eu_x", "", "support", "visitor"), "GET", "/api/apps/support"); got != http.StatusForbidden {
		t.Errorf("a visitor token without its owner is refused everywhere: %d", got)
	}
	if got := guarded(t, visitorClaims("eu_x", "eu_x", "support", "visitor"), "GET", "/api/apps/support"); got != http.StatusForbidden {
		t.Errorf("a visitor posing as its own owner is refused: %d", got)
	}
	owner := &VerifierClaims{UserID: "owner-1", Raw: map[string]any{"sub": "owner-1"}}
	for _, path := range []string{"/api/voice/lines", "/api/apps", "/api/credentials"} {
		if got := guarded(t, owner, "GET", path); got != http.StatusOK {
			t.Errorf("an ordinary FluxRT token is never touched (%s): %d", path, got)
		}
	}
	if got := guarded(t, nil, "GET", "/api/apps"); got != http.StatusOK {
		t.Errorf("a request without claims is left to the other checks: %d", got)
	}
}

func TestEmbedUser_AVisitorRunsTheOwnersAgentAndNoOther(t *testing.T) {
	d := &Daemon{}
	ctx := context.Background()
	private := &appmgr.App{AppID: "support", OwnerUserID: "owner-1", Visibility: appmgr.VisibilityProduction}
	other := &appmgr.App{AppID: "billing", OwnerUserID: "owner-1", Visibility: appmgr.VisibilityProduction}
	stranger := &appmgr.App{AppID: "support", OwnerUserID: "someone-else", Visibility: appmgr.VisibilityProduction}
	if d.appRunnable(ctx, private, "eu_anna") {
		t.Fatal("an unknown visitor runs nothing")
	}
	rememberEmbedUser(&embedUser{User: "eu_anna", Owner: "owner-1", App: "support", Key: "k1", Connectors: "visitor"})
	if !d.appRunnable(ctx, private, "eu_anna") {
		t.Fatal("a visitor runs the owner's private agent it was embedded for")
	}
	if d.appRunnable(ctx, other, "eu_anna") || d.appRunnable(ctx, stranger, "eu_anna") {
		t.Fatal("a visitor never runs another agent, nor someone else's agent of the same name")
	}
	if !d.appRunnable(ctx, private, "owner-1") || d.appRunnable(ctx, private, "owner-2") {
		t.Fatal("ordinary visibility is unchanged")
	}
}

func TestEmbedUser_VisitorsNeverGetTheCreatorsAccountsUnlessChosen(t *testing.T) {
	claims := func(mode any) *VerifierClaims {
		raw := map[string]any{"token_use": "embed_user", "owner": "owner-7", "project": "p1", "apps": []any{"support"}}
		if mode != nil {
			raw["connectors"] = mode
		}
		return &VerifierClaims{UserID: "eu_zoe", Raw: raw}
	}
	for _, mode := range []any{nil, "", "everyone", "visitor"} {
		if got := embedUserFromClaims(claims(mode)).Connectors; got != "visitor" {
			t.Fatalf("connectors %v: a visitor got %q, never the creator's accounts without the creator's choice", mode, got)
		}
	}
	if got := embedUserFromClaims(claims("owner")).Connectors; got != "owner" {
		t.Fatalf("the creator's explicit choice was dropped: %q", got)
	}
}

func TestEmbedUser_ConnectorsUseTheOwnersChoicesAndTheRightAccount(t *testing.T) {
	rememberEmbedUser(&embedUser{User: "eu_bob", Owner: "owner-9", App: "support", Key: "k1", Connectors: "visitor"})
	rememberEmbedUser(&embedUser{User: "eu_eve", Owner: "owner-9", App: "support", Key: "k2", Connectors: "owner"})
	for user, want := range map[string][2]string{
		"eu_bob":   {"owner-9", "eu_bob"},
		"eu_eve":   {"owner-9", "owner-9"},
		"owner-9":  {"owner-9", "owner-9"},
		"eu_ghost": {"eu_ghost", "eu_ghost"},
	} {
		a, c := connectorAccounts(user)
		if a != want[0] || c != want[1] {
			t.Errorf("%s: associate as %s, connect as %s; want %v", user, a, c, want)
		}
	}

	var got map[string]any
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &got)
		_, _ = w.Write([]byte(`{"tools":[]}`))
	}))
	defer hub.Close()
	t.Setenv("FLUXRT_CONNECTORS_URL", hub.URL)
	t.Setenv("FLUXRT_CONNECTORS_SECRET", "s")
	client, ok := connector.NewClient()
	if !ok {
		t.Fatal("hub client")
	}
	if _, err := client.ListTools(context.Background(), "eu_bob", "support"); err != nil {
		t.Fatal(err)
	}
	if connect, set := got["connect_as"]; got["user_id"] != "eu_bob" || got["associate_as"] != "owner-9" || (set && connect != "eu_bob") {
		t.Fatalf("the hub is told whose choices and whose account: %v", got)
	}
	got = nil
	if _, err := client.ListTools(context.Background(), "owner-9", "support"); err != nil {
		t.Fatal(err)
	}
	if _, extra := got["associate_as"]; extra {
		t.Fatalf("an ordinary user's call is unchanged: %v", got)
	}
}

func TestEmbedUser_AVisitorKeepsEveryChatFeatureButNeverReachesAccountsInfraOrBilling(t *testing.T) {
	marie := visitorClaims("eu_marie", "owner-1", "support", "visitor")
	s := "/api/apps/support/sessions/0b6f3f1e-6a4b-4f3e-9d2a-6f1c2b3a4d5e"
	for _, ok := range []struct{ method, path string }{
		{"GET", s}, {"PATCH", s}, {"DELETE", s},
		{"GET", s + "/history"}, {"GET", s + "/state"}, {"GET", s + "/snapshot"}, {"GET", s + "/agents"},
		{"POST", s + "/agents/main/cancel"}, {"GET", s + "/queue"}, {"POST", s + "/queue/clear"}, {"DELETE", s + "/queue/q1"},
		{"POST", s + "/messages"}, {"POST", s + "/abort"}, {"POST", s + "/compact"},
		{"GET", s + "/feedback"}, {"POST", s + "/feedback"}, {"GET", s + "/reactions"}, {"POST", s + "/reactions"},
		{"GET", s + "/tasks"}, {"POST", s + "/tasks/t1/cancel"}, {"GET", s + "/export"}, {"GET", s + "/model"},
		{"GET", s + "/workspace/tree"}, {"GET", s + "/workspace/changes"}, {"GET", s + "/workspace/files/src/a.ts"},
		{"PUT", s + "/workspace/files/src/a.ts"}, {"POST", s + "/workspace/files/approve"}, {"POST", s + "/workspace/files/reject"},
		{"GET", s + "/preview"}, {"GET", s + "/preview/token"}, {"GET", s + "/images/i1"},
		{"POST", s + "/page/attach"}, {"POST", s + "/page/response"}, {"GET", s + "/voice/audio"}, {"POST", s + "/voice/room"},
		{"GET", "/api/apps/support/sessions/search"},
		{"GET", s + "/memory"}, {"POST", s + "/fork"}, {"GET", s + "/pins"}, {"POST", s + "/pins"},
		{"GET", s + "/workspace/search"}, {"GET", s + "/workspace/find"}, {"GET", s + "/workspace/diff"},
		{"GET", s + "/workspace/history"}, {"GET", s + "/workspace/trash"}, {"POST", s + "/workspace/trash/restore"},
		{"DELETE", s + "/workspace/files/src/a.ts"}, {"POST", s + "/workspace/files/src/a.ts/revert"},
		{"POST", s + "/workspace/files/approve-hunks"}, {"POST", s + "/workspace/revert"}, {"POST", s + "/workspace/fileop"},
		{"POST", s + "/workspace/upload/docs/a.pdf"}, {"GET", s + "/workspace/download/out.pdf"},
		{"GET", s + "/preview/serve/index.html"},
	} {
		if got := guarded(t, marie, ok.method, ok.path); got != http.StatusOK {
			t.Errorf("%s %s is a chat feature a visitor keeps: %d", ok.method, ok.path, got)
		}
	}
	for _, no := range []struct{ method, path string }{
		{"PUT", s + "/model"}, {"PUT", s + "/identity"},
		{"POST", s + "/github/push"}, {"POST", s + "/github/link"}, {"GET", s + "/github/status"},
		{"POST", s + "/vercel/deploy"}, {"POST", s + "/vercel/env"}, {"POST", s + "/cloudflare/deploy"}, {"POST", s + "/cloudflare/domain"},
		{"POST", s + "/supabase/create"}, {"GET", s + "/clouddb/overview"}, {"POST", s + "/env-vars"},
		{"POST", s + "/channel/post"}, {"GET", s + "/channel/members"}, {"POST", s + "/tools/execute"}, {"POST", s + "/lsp"},
		{"DELETE", "/api/apps/support/sessions"}, {"POST", "/api/apps/support/sessions/search"},
		{"POST", s + "/workspace/commit"}, {"POST", s + "/workspace/import"}, {"POST", s + "/workspace/git-status"},
		{"POST", s + "/workspace/fork"}, {"POST", s + "/preview/runtime"}, {"POST", s + "/preview/browser-viewport"},
		{"GET", s + "/preview/api/tok/x"}, {"POST", s + "/lsp-cancel"}, {"POST", s + "/resume"}, {"POST", s + "/undo"},
		{"GET", s + "/some-route-added-later"}, {"POST", s + "/workspace/files/a.ts/something"},
		{"PATCH", s + "/workspace/files/a.ts"}, {"GET", s + "/workspace//tree"}, {"POST", s + "/messages/x"},
		{"GET", s + "/voice/room"}, {"POST", s + "/voice/room/x"},
	} {
		if got := guarded(t, marie, no.method, no.path); got != http.StatusForbidden {
			t.Errorf("%s %s must stay closed to a visitor: %d", no.method, no.path, got)
		}
	}
}

func TestEmbedUser_OnlyVisitorProjectsLetEndUsersConnectAKey(t *testing.T) {
	if got := guarded(t, visitorClaims("eu_kim", "owner-1", "support", "visitor"), "POST", "/api/connectors/connect-key"); got != http.StatusOK {
		t.Fatalf("a visitor project lets its user connect their own key: %d", got)
	}
	if got := guarded(t, visitorClaims("eu_kim", "owner-1", "support", "owner"), "POST", "/api/connectors/connect-key"); got == http.StatusOK {
		t.Fatal("a project on the creator's accounts never lets its users connect anything")
	}
	if got := guarded(t, visitorClaims("eu_kim", "owner-1", "support", "visitor"), "POST", "/api/connectors/associate"); got == http.StatusOK {
		t.Fatal("which connectors the agent may use stays the creator's choice")
	}
}

func TestEmbedUser_AVisitorNeverSeesWhereItsConversationLivesOnTheServer(t *testing.T) {
	body := map[string]any{
		"session_id": "s1", "workdir": "/var/lib/fluxrt/workdirs/u/s1",
		"snapshot": map[string]any{"workdir": "/x", "title": "t"},
		"list":     []any{map[string]any{"workdir": "/y", "id": "a"}},
	}
	rec := httptest.NewRecorder()
	writeJSON(apihttp.VisitorWriter{ResponseWriter: rec}, http.StatusOK, body)
	if strings.Contains(rec.Body.String(), "workdir") || !strings.Contains(rec.Body.String(), `"title":"t"`) {
		t.Fatalf("a visitor gets the data without server paths: %s", rec.Body.String())
	}
	rec = httptest.NewRecorder()
	writeJSON(rec, http.StatusOK, body)
	if !strings.Contains(rec.Body.String(), "workdir") {
		t.Fatalf("the owner's own client keeps them: %s", rec.Body.String())
	}
}

func TestEmbedUser_AVisitorsScreensCallOnlyItsAgentsScreenFunctions(t *testing.T) {
	marie := visitorClaims("eu_marie", "owner-1", "support", "visitor")
	for _, ok := range []struct{ method, path string }{
		{"GET", "/api/apps/support/functions/access"}, {"POST", "/api/apps/support/functions/my_orders/call"},
	} {
		if got := guarded(t, marie, ok.method, ok.path); got != http.StatusOK {
			t.Errorf("%s %s: %d", ok.method, ok.path, got)
		}
	}
	for _, no := range []struct{ method, path string }{
		{"GET", "/api/apps/support/functions"}, {"GET", "/api/apps/support/functions/runs"},
		{"POST", "/api/apps/support/functions/my_orders/test"}, {"GET", "/api/apps/support/functions/my_orders/call"},
		{"POST", "/api/apps/other/functions/my_orders/call"}, {"GET", "/api/apps/other/functions/access"},
		{"POST", "/api/apps/support/functions/a/b/call"}, {"POST", "/api/apps/support/functions//call"},
	} {
		if got := guarded(t, marie, no.method, no.path); got != http.StatusForbidden {
			t.Errorf("%s %s must stay closed to a visitor: %d", no.method, no.path, got)
		}
	}
}
