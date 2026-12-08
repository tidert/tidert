package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/fluxrt/fluxrt/runtime/internal/application/publicapi"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

// End to end through the real chain (end-user token -> auth -> visitor guard ->
// session API): two end users of one project never reach each other's
// conversations, and the owner of a conversation keeps it.
func TestPublishedEndToEnd_EndUsersNeverReachEachOther(t *testing.T) {
	h := newAPIHarness(t)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.PublicProject{}, &models.PublicProjectKey{}, &models.PublicEndUser{}, &models.PublicEndUserSession{}, &models.PublicUsage{}); err != nil {
		t.Fatal(err)
	}
	h.daemon.gdb = db
	h.daemon.cfg.PublicAPI.Enabled = true

	ctx := context.Background()
	st := publicapi.New(db)
	p, _ := st.CreateProject(ctx, "user:creator", "creator", "P")
	on, agents := true, []string{"app-1"}
	p, _ = st.UpdateProject(ctx, "user:creator", p.ID, publicapi.ProjectPatch{Enabled: &on, Agents: &agents})
	u1, _ := st.EnsureEndUser(ctx, p.ID, "cust-1", publicapi.UserToken, "")
	u2, _ := st.EnsureEndUser(ctx, p.ID, "cust-2", publicapi.UserToken, "")
	mint := func(u *models.PublicEndUser) string {
		return publicapi.MintEndUserToken(h.daemon.endUserTokenKey(), publicapi.EndUserClaims{
			ProjectID: p.ID, EndUserID: u.ID, Exp: time.Now().Add(time.Hour).Unix(),
		})
	}
	tok1, tok2 := mint(u1), mint(u2)

	key := newRSAKey(t, "key-1")
	ts := newJWKSTestServer(t, key)
	chain := jwtAuthMiddleware(makeVerifier(t, ts, ts.URL(), ""), false, h.daemon.exchangeCredential)(authMiddleware(embedUserGuard(h.mux)))
	do := func(method, path, tok, body string) (int, string) {
		var rdr io.Reader
		if body != "" {
			rdr = strings.NewReader(body)
		}
		req := httptest.NewRequest(method, path, rdr)
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		chain.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}

	code, body := do("POST", "/api/apps/app-1/sessions", tok1, `{"title":"Mine"}`)
	if code != http.StatusCreated {
		t.Fatalf("end user 1 creates a conversation: %d %s", code, body)
	}
	var created map[string]any
	decodeBody(t, []byte(body), &created)
	sid := created["session_id"].(string)
	seedConversation(t, h, sid, 2)

	base := "/api/apps/app-1/sessions/" + sid
	if code, body := do("GET", base, tok1, ""); code != http.StatusOK {
		t.Fatalf("end user 1 reads its conversation: %d %s", code, body)
	}

	for _, c := range []struct{ method, path, body string }{
		{"GET", base, ""},
		{"GET", base + "/history", ""},
		{"GET", base + "/events", ""},
		{"GET", base + "/state", ""},
		{"GET", base + "/memory", ""},
		{"GET", base + "/queue", ""},
		{"POST", base + "/messages", `{"text":"hi"}`},
		{"POST", base + "/abort", `{}`},
		{"POST", base + "/fork", `{}`},
		{"GET", base + "/export", ""},
		{"DELETE", base, ""},
	} {
		if code, body := do(c.method, c.path, tok2, c.body); code < 400 {
			t.Errorf("%s %s by end user 2: %d %.200s (must be denied)", c.method, strings.TrimPrefix(c.path, base), code, body)
		}
	}
	if code, body := do("GET", "/api/apps/app-1/sessions", tok2, ""); code == http.StatusOK && strings.Contains(body, sid) {
		t.Errorf("end user 2 lists end user 1's conversation")
	}
	if code, _ := do("POST", "/api/apps/app-9/sessions", tok1, `{"title":"x"}`); code != http.StatusForbidden {
		t.Errorf("end user reached an agent the project does not expose: %d", code)
	}
	if code, _ := do("GET", base, tok1, ""); code != http.StatusOK {
		t.Errorf("end user 1 lost its conversation: %d", code)
	}
}
