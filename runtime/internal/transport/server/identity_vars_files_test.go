package server

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/identity"
)

func TestIdentityVars_AnUploadedFileReachesTheAgentAsItsPathNotItsName(t *testing.T) {
	h := newIdentitiesHarness(t)
	dir := filepath.Join(t.TempDir(), "books")
	writeMinimalAppForHarness(t, dir, "books")
	manifest, _ := os.ReadFile(filepath.Join(dir, "app.yaml"))
	manifest = []byte(strings.Replace(string(manifest), "  category: coding\n", "  category: coding\n  identity:\n    job_sheet:\n      - { id: logo, label: Logo, type: image, shared: true }\n", 1))
	if err := os.WriteFile(filepath.Join(dir, "app.yaml"), manifest, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := h.daemon.appMgr.Install(context.Background(), dir, ""); err != nil {
		t.Fatalf("install: %v", err)
	}
	code, out := h.do(t, "POST", "/api/identities", "alice", map[string]any{"handle": "hugo", "name": "Hugo", "title": "Comptable", "app_id": "books"})
	if code != http.StatusCreated {
		t.Fatalf("recruit: %d %v", code, out)
	}
	path := "/srv/.fluxrt/workdirs/_company/alice/logo.png"
	if err := identity.New(h.daemon.gdb).SetCompanyAnswers(context.Background(), "alice", identity.UserScope("alice"), `{"logo":{"label":"Your logo","value":"`+path+`","text":"logo.png"},"company_name":{"label":"Nom","value":"Boulangerie Lemoine"}}`); err != nil {
		t.Fatal(err)
	}
	_, sess := h.do(t, "POST", "/api/apps/books/sessions", "alice", map[string]any{})
	sid, _ := sess["session_id"].(string)
	if err := h.daemon.bindSessionIdentity(context.Background(), sid, "books", "alice", "hugo", true); err != nil {
		t.Fatal(err)
	}
	company, _ := h.daemon.identityVarsForSession(sid)
	if company["logo"] != path || company["company_name"] != "Boulangerie Lemoine" {
		t.Fatalf("the agent must get the file's path to print it: %v", company)
	}
}
