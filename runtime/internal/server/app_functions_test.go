package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/fluxrt/fluxrt/runtime/internal/appmgr"
	"github.com/fluxrt/fluxrt/runtime/internal/config"
	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
	"github.com/go-chi/chi/v5"
)

func TestAppDatabase_FunctionsKeepDataInAFileBesideTheApp(t *testing.T) {
	dir := t.TempDir()
	h := functionsHost{dir: dir}
	ctx := context.Background()
	if _, err := h.DB(ctx, "CREATE TABLE orders (id INTEGER PRIMARY KEY, who TEXT, total REAL)", nil); err != nil {
		t.Fatal(err)
	}
	evil := "O'Brien'); DROP TABLE orders;--"
	w, err := h.DB(ctx, "INSERT INTO orders (who, total) VALUES (?, ?)", []any{evil, 12.5})
	if err != nil || w.(map[string]any)["rows_written"] != int64(1) {
		t.Fatalf("insert: %v %v", w, err)
	}
	got, err := h.DB(ctx, "SELECT who, total FROM orders WHERE total > ?", []any{10})
	rows, _ := got.([]map[string]any)
	if err != nil || len(rows) != 1 || rows[0]["who"] != evil || rows[0]["total"] != 12.5 {
		t.Fatalf("select: %v %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dir, appDBFile)); err != nil {
		t.Fatalf("the database is not kept with the app: %v", err)
	}
	db, err := openAppDB(dir)
	if err != nil {
		t.Fatal(err)
	}
	res, err := runOnAppDB(ctx, db, "SELECT count(*) AS n FROM orders", nil)
	if err != nil || len(res.Rows) != 1 || res.Rows[0]["n"] != int64(1) {
		t.Fatalf("the agent's SQL does not see the functions' rows: %+v %v", res, err)
	}
}

func TestAppDatabase_EachAppHasItsOwn(t *testing.T) {
	ctx := context.Background()
	a, b := functionsHost{dir: t.TempDir()}, functionsHost{dir: t.TempDir()}
	if _, err := a.DB(ctx, "CREATE TABLE secrets (v TEXT)", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := b.DB(ctx, "SELECT * FROM secrets", nil); err == nil {
		t.Fatal("one app reads another app's table")
	}
	if _, err := (functionsHost{}).DB(ctx, "SELECT 1", nil); err == nil {
		t.Fatal("an app with no folder got a database")
	}
}

func TestEmbedUser_AVisitorNeverTouchesTheAppsFunctions(t *testing.T) {
	marie := visitorClaims("eu_marie", "owner-1", "support", "visitor")
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/apps/support/functions"},
		{"GET", "/api/apps/support/functions/runs"},
		{"POST", "/api/apps/support/functions/refund/test"},
	} {
		if got := guarded(t, marie, c.method, c.path); got != http.StatusForbidden {
			t.Errorf("%s %s is the owner's: %d", c.method, c.path, got)
		}
	}
}

func TestFunctionChangesNeverHoldATurn(t *testing.T) {
	dir := t.TempDir()
	fn := filepath.Join(dir, "functions", "a.ts")
	_ = os.MkdirAll(filepath.Dir(fn), 0o755)
	write := func(desc string) {
		_ = os.WriteFile(fn, []byte(`export default defineTool({ description: "`+desc+`", async run() { return 1; } });`), 0o644)
		future := time.Now().Add(time.Duration(len(desc)) * time.Second)
		_ = os.Chtimes(fn, future, future)
	}
	write("one")
	f := newAppFunctions()
	first := f.specsFor(context.Background(), "app", dir)
	if len(first) != 1 || first[0].Error != "" {
		t.Skipf("functions runtime unavailable here: %+v", first)
	}
	write("two!")
	if got := f.specsFor(context.Background(), "app", dir, false); got[0].Description != "one" {
		t.Fatalf("a turn gets the last known functions at once, not a wait: %+v", got)
	}
	if got := f.specsFor(context.Background(), "app", dir); got[0].Description != "two!" {
		t.Fatalf("a caller that waits gets the new ones: %+v", got)
	}
}

func TestFunctionsGetTheRealSecretsNotTheMaskedListing(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.UserAppSecret{}); err != nil {
		t.Fatal(err)
	}
	for _, s := range []*secretStore{newSecretStore(), newPersistedSecretStore(db, plainSealer{})} {
		s.set("owner", "acme", "PAY_KEY", "sk_live_123")
		if got := s.all("owner", "acme")["PAY_KEY"]; got != "********" {
			t.Errorf("the listing stays masked: %q", got)
		}
		if got := s.values("owner", "acme")["PAY_KEY"]; got != "sk_live_123" {
			t.Errorf("functions need the real value: %q", got)
		}
	}
}

func TestTheAgentOnlyGetsItsOwnFunctions(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "functions"), 0o755)
	write := func(name, body string) {
		_ = os.WriteFile(filepath.Join(dir, "functions", name+".ts"), []byte(body), 0o644)
	}
	write("quote", `export default defineTool({ description: "q", async run() { return 1; } });`)
	write("board", `export default defineTool({ description: "b", screen: true, agent: false, async run() { return 1; } });`)
	write("paid", `export default defineTool({ description: "p", webhook: true, async run() { return 1; } });`)
	write("_lib", `export const x = 1;`)
	d := &Daemon{functions: newAppFunctions()}
	tools := d.appFunctionTools("app", dir)
	if len(tools) == 0 {
		t.Skip("functions runtime unavailable here")
	}
	var names []string
	for _, tl := range tools {
		names = append(names, tl.Name)
	}
	if len(names) != 1 || names[0] != "context_builder__fn_quote" {
		t.Fatalf("screen-only, webhook and _shared files are not agent tools: %v", names)
	}
}

func TestScreenFunctionsOnlyForPeopleWhoCanSeeTheApp(t *testing.T) {
	cfg := config.Defaults()
	cfg.Auth.Enabled = true
	d := &Daemon{cfg: &cfg, functions: newAppFunctions(), appMgr: &fakeAppMgr{apps: map[string]*appmgr.RuntimeApp{
		"private": {Meta: &appmgr.App{AppID: "private", Enabled: true, OwnerUserID: "user-A", Visibility: appmgr.VisibilityProduction}},
	}}}
	r := chi.NewRouter()
	r.Group(func(r chi.Router) {
		r.Use(authMiddleware)
		r.Get("/api/apps/{app_id}/functions/access", d.appFunctionsAccess)
		r.Post("/api/apps/{app_id}/functions/{name}/call", d.callScreenFunction)
	})
	do := func(method, path, user string) string {
		req := httptest.NewRequest(method, path, strings.NewReader("{}"))
		req.Header.Set("Authorization", "Bearer jwt-"+user)
		req.Header.Set("X-User-ID", user)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		var out struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out.Error
	}
	for _, p := range []struct{ method, path string }{
		{"GET", "/api/apps/private/functions/access"}, {"POST", "/api/apps/private/functions/list_orders/call"},
	} {
		if got := do(p.method, p.path, "user-B"); got != "app_not_found" {
			t.Errorf("%s %s by someone who cannot see the app: %q", p.method, p.path, got)
		}
		if got := do(p.method, p.path, "user-A"); got == "app_not_found" {
			t.Errorf("%s %s by the owner must pass the gate", p.method, p.path)
		}
	}
}
