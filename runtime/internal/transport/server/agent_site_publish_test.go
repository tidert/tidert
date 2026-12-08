package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/fluxrt/fluxrt/runtime/internal/application/publicapi"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/config"
)

func TestPrepareAgentSite_OpensProjectAndWritesConfigOnce(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	_ = db.AutoMigrate(&models.PublicProject{}, &models.PublicProjectKey{}, &models.PublicEndUser{}, &models.PublicEndUserSession{}, &models.PublicUsage{})
	paths := sessionstore.NewPaths(t.TempDir())
	d := &Daemon{gdb: db, sessionPaths: paths, cfg: &config.Config{PublicAPI: config.PublicAPI{Enabled: true}}}
	d.cfg.Server.PublicBaseURL = "https://api.example.test"
	ctx := context.Background()
	st := publicapi.New(db)

	p, err := st.CreateProject(ctx, "user:u1", "u1", "Maison")
	if err != nil {
		t.Fatal(err)
	}
	agents := []string{"maison-lumiere"}
	if _, err := st.UpdateProject(ctx, "user:u1", p.ID, publicapi.ProjectPatch{Agents: &agents}); err != nil {
		t.Fatal(err)
	}
	if err := sessionstore.WriteMetaAtomic(paths.SessionDir("s1"), &sessionstore.Meta{SessionID: "s1", WorkspaceAppID: "maison-lumiere"}, false); err != nil {
		t.Fatal(err)
	}

	dist := t.TempDir()
	origin := "https://maison-x1.fluxrt.app"
	if err := d.prepareAgentSite(ctx, "s1", "u1", dist, origin); err != nil {
		t.Fatal(err)
	}
	var cfg agentSiteConfig
	raw, err := os.ReadFile(filepath.Join(dist, "fluxrt.json"))
	if err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(raw, &cfg)
	if cfg.URL != "https://api.example.test" || cfg.Agent != "maison-lumiere" {
		t.Fatalf("config = %+v", cfg)
	}
	got, kind, err := st.ResolveKey(ctx, cfg.PublishableKey)
	if err != nil || got.ID != p.ID || kind != publicapi.KeyPublic {
		t.Fatalf("the written key must be a publishable key of this project: %v %v", err, kind)
	}
	if !publicapi.AllowsOrigin(got, origin) || !publicapi.SettingsOf(got).Guests {
		t.Fatal("the project must accept the site's origin and guests")
	}

	// A redeploy reuses the same key and does not duplicate the origin.
	if err := d.prepareAgentSite(ctx, "s1", "u1", dist, origin); err != nil {
		t.Fatal(err)
	}
	var again agentSiteConfig
	raw, _ = os.ReadFile(filepath.Join(dist, "fluxrt.json"))
	_ = json.Unmarshal(raw, &again)
	if again.PublishableKey != cfg.PublishableKey {
		t.Fatal("a redeploy must reuse the site key")
	}
	keys, _ := st.ListKeys(ctx, "user:u1", p.ID)
	if len(keys) != 1 {
		t.Fatalf("one site key expected, got %d", len(keys))
	}

	// A session that is not building a Studio agent (a Craft site) is untouched.
	other := t.TempDir()
	if err := d.prepareAgentSite(ctx, "no-such-session", "u1", other, origin); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(other, "fluxrt.json")); !os.IsNotExist(err) {
		t.Fatal("a non-agent site must not get a fluxrt.json")
	}

}
