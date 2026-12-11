package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/tidert/tidert/runtime/internal/application/publicapi"
	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
	"github.com/tidert/tidert/runtime/internal/platform/config"
)

type publishedAuthFixture struct {
	d     *Daemon
	st    *publicapi.Store
	chain http.Handler
	proj  *models.PublicProject
	user  *models.PublicEndUser
}

func newPublishedAuthFixture(t *testing.T, enabled bool) *publishedAuthFixture {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.PublicProject{}, &models.PublicProjectKey{}, &models.PublicEndUser{}, &models.PublicEndUserSession{}, &models.PublicUsage{}); err != nil {
		t.Fatal(err)
	}
	d := &Daemon{gdb: db, cfg: &config.Config{PublicAPI: config.PublicAPI{Enabled: enabled}}}
	st := publicapi.New(db)
	ctx := context.Background()
	p, _ := st.CreateProject(ctx, "user:creator", "creator", "P")
	on, agents := true, []string{"app-1", "app-2"}
	p, _ = st.UpdateProject(ctx, "user:creator", p.ID, publicapi.ProjectPatch{Enabled: &on, Agents: &agents})
	u, _ := st.EnsureEndUser(ctx, p.ID, "cust-1", publicapi.UserToken, "")

	key := newRSAKey(t, "key-1")
	ts := newJWKSTestServer(t, key)
	v := makeVerifier(t, ts, ts.URL(), "")
	echo := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e := embedUserOf(r.Context())
		w.Header().Set("X-Seen-User", userIDOf(r.Context()))
		if e != nil {
			w.Header().Set("X-Seen-Owner", e.Owner)
			w.Header().Set("X-Seen-Project", e.Project)
		}
		w.Header().Set("X-Seen-Gateway", gatewayTokenOf(r.Context()))
		w.WriteHeader(http.StatusOK)
	})
	chain := jwtAuthMiddleware(v, false, d.exchangeCredential)(authMiddleware(embedUserGuard(echo)))
	return &publishedAuthFixture{d: d, st: st, chain: chain, proj: p, user: u}
}

func (f *publishedAuthFixture) token(exp time.Time) string {
	return publicapi.MintEndUserToken(f.d.endUserTokenKey(), publicapi.EndUserClaims{
		ProjectID: f.proj.ID, EndUserID: f.user.ID, Exp: exp.Unix(),
	})
}

func (f *publishedAuthFixture) get(path, bearer string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	f.chain.ServeHTTP(rec, req)
	return rec
}

func TestPublishedAuth_EndUserBecomesAScopedVisitor(t *testing.T) {
	f := newPublishedAuthFixture(t, true)
	tok := f.token(time.Now().Add(time.Hour))

	rec := f.get("/api/apps/app-2/sessions", tok)
	if rec.Code != http.StatusOK {
		t.Fatalf("exposed agent: %d %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("X-Seen-User"); got != publicapi.EndUserPrincipal(f.user) {
		t.Errorf("identity = %q", got)
	}
	if rec.Header().Get("X-Seen-Owner") != "creator" || rec.Header().Get("X-Seen-Project") != f.proj.ID {
		t.Errorf("visitor not tied to the creator/project: owner=%q project=%q", rec.Header().Get("X-Seen-Owner"), rec.Header().Get("X-Seen-Project"))
	}
	if rec.Header().Get("X-Seen-Gateway") != "" {
		t.Errorf("an end user must never carry a gateway credential of the creator")
	}

	for _, path := range []string{"/api/apps/app-3/sessions", "/api/apps/app-3", "/api/settings", "/api/automations", "/api/published-projects", "/api/apps/app-1/secrets"} {
		if rec := f.get(path, tok); rec.Code != http.StatusForbidden {
			t.Errorf("%s: %d, want 403", path, rec.Code)
		}
	}
}

func TestPublishedAuth_InvalidTokensAreRefused(t *testing.T) {
	f := newPublishedAuthFixture(t, true)
	valid := f.token(time.Now().Add(time.Hour))
	cases := map[string]string{
		"expired":  f.token(time.Now().Add(-time.Minute)),
		"tampered": tamperSignature(valid),
		"foreign":  publicapi.MintEndUserToken(publicapi.DeriveTokenKey([]byte("other")), publicapi.EndUserClaims{ProjectID: f.proj.ID, EndUserID: f.user.ID, Exp: time.Now().Add(time.Hour).Unix()}),
	}
	for name, tok := range cases {
		if rec := f.get("/api/apps/app-1/sessions", tok); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s token: %d", name, rec.Code)
		}
	}

	ctx := context.Background()
	_ = f.st.SetEndUserDisabled(ctx, "user:creator", f.proj.ID, f.user.ID, true)
	if rec := f.get("/api/apps/app-1/sessions", valid); rec.Code != http.StatusUnauthorized {
		t.Errorf("blocked end user: %d", rec.Code)
	}
	_ = f.st.SetEndUserDisabled(ctx, "user:creator", f.proj.ID, f.user.ID, false)
	off := false
	_, _ = f.st.UpdateProject(ctx, "user:creator", f.proj.ID, publicapi.ProjectPatch{Enabled: &off})
	if rec := f.get("/api/apps/app-1/sessions", valid); rec.Code != http.StatusUnauthorized {
		t.Errorf("disabled project: %d", rec.Code)
	}
}

func TestPublishedAuth_FlagOffRefusesEndUserTokens(t *testing.T) {
	f := newPublishedAuthFixture(t, false)
	if rec := f.get("/api/apps/app-1/sessions", f.token(time.Now().Add(time.Hour))); rec.Code != http.StatusUnauthorized {
		t.Errorf("end-user token accepted with public_api off: %d", rec.Code)
	}
}

func TestExchangeAPIKey_RefusesAnythingButDK(t *testing.T) {
	d := &Daemon{}
	for _, raw := range []string{"eut_abc.def", "pk_123", "sk_123", "eyJhbGciOi"} {
		if _, err := d.exchangeAPIKey(context.Background(), raw); !errors.Is(err, errAPIKeyInvalid) {
			t.Errorf("%q reached the auth service: %v", raw, err)
		}
	}
	if !strings.HasPrefix(apiKeyPrefix, "dk_") {
		t.Fatal("dk_ prefix changed")
	}
}

func tamperSignature(tok string) string {
	b := []byte(tok)
	i := strings.LastIndexByte(tok, '.') + 1
	if b[i] == 'A' {
		b[i] = 'B'
	} else {
		b[i] = 'A'
	}
	return string(b)
}
