package server

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/appmgr"
	"github.com/fluxrt/fluxrt/runtime/internal/compiler"
	"github.com/fluxrt/fluxrt/runtime/internal/compiler/catalog"
	"github.com/fluxrt/fluxrt/runtime/internal/config"
	"github.com/fluxrt/fluxrt/runtime/internal/persistence/db"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func retiredApp(appID, module, model string) string {
	return "schema_version: 2\n" +
		"app:\n" +
		"  app_id: " + appID + "\n" +
		"  name: Retired\n" +
		"  version: \"0.1.0\"\n" +
		"tools:\n" +
		"  modules:\n" +
		"    " + module + ":\n" +
		"agents:\n" +
		"  - id: main\n" +
		"    role: worker\n" +
		"    brain: { provider: openai, backend: openai_compat, model: " + model + ", config: { api_key: placeholder } }\n" +
		"    system_prompt: hi\n" +
		"  - id: helper\n" +
		"    role: worker\n" +
		"    brain:\n" +
		"      provider: openai\n" +
		"      backend: openai_compat\n" +
		"      model: \"" + model + "\"\n" +
		"      config:\n" +
		"        api_key: placeholder\n" +
		"    system_prompt: \"keep " + model + "-pro in this text\"\n"
}

func TestAnArchivedModelIsSwappedInEveryAgentAtBootAndABrokenOneIsLeftAsItWas(t *testing.T) {
	gdb, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "r.sqlite")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(gdb); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s, err := gdb.DB(); err == nil {
			_ = s.Close()
		}
	})
	root := filepath.Join(t.TempDir(), "apps")
	_ = os.MkdirAll(root, 0o755)
	mgr, err := appmgr.New(appmgr.Config{
		DB: gdb, Root: root,
		Compiler: compiler.New().WithSources(catalog.DirSource{Dir: repoManifestsDirForServer(t)}),
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Hub:      appmgr.HubConfig{URL: "http://invalid", Timeout: 1, VerifySSL: true, MaxArchiveBytes: 1 << 20},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	src := filepath.Join(t.TempDir(), "kept")
	_ = os.MkdirAll(src, 0o755)
	_ = os.WriteFile(filepath.Join(src, "app.yaml"), []byte(retiredApp("kept", "database", "old-free")), 0o644)
	if _, err := mgr.InstallWithOpts(ctx, src, "", appmgr.InstallOpts{Visibility: appmgr.VisibilityDebug, OwnerUserID: "alice", Origin: appmgr.OriginStudio}); err != nil {
		t.Fatalf("install: %v", err)
	}
	broken := filepath.Join(t.TempDir(), "broken")
	_ = os.MkdirAll(broken, 0o755)
	_ = os.WriteFile(filepath.Join(broken, "app.yaml"), []byte(retiredApp("broken", "database", "old-free")), 0o644)
	if _, err := mgr.InstallWithOpts(ctx, broken, "", appmgr.InstallOpts{Visibility: appmgr.VisibilityDebug, OwnerUserID: "alice", Origin: appmgr.OriginStudio}); err != nil {
		t.Fatalf("install broken: %v", err)
	}
	brokenYAML := filepath.Join(root, "broken", "app.yaml")
	raw, _ := os.ReadFile(brokenYAML)
	brokenSrc := strings.Replace(string(raw), "    database:\n", "    no_such_module:\n", 1)
	_ = os.WriteFile(brokenYAML, []byte(brokenSrc), 0o644)
	_ = os.MkdirAll(filepath.Join(root, ".drafts", "d1"), 0o755)
	draft := filepath.Join(root, ".drafts", "d1", "app.yaml")
	_ = os.WriteFile(draft, []byte(retiredApp("d1", "database", "old-free")), 0o644)
	_ = os.MkdirAll(filepath.Join(root, ".drafts", "u1", "d2"), 0o755)
	userDraft := filepath.Join(root, ".drafts", "u1", "d2", "app.yaml")
	_ = os.WriteFile(userDraft, []byte(retiredApp("d2", "database", "old-free")), 0o644)

	d := &Daemon{appMgr: mgr, cfg: &config.Config{Apps: config.Apps{Root: root, RetiredModels: []config.RetiredModel{{From: "old-free", To: "new-model"}}}}}
	d.retireModels(ctx)

	rt, err := mgr.Get(ctx, "kept")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range rt.Definition.Agents {
		if a.Brain.Model != "new-model" {
			t.Fatalf("agent %s still runs on %q", a.ID, a.Brain.Model)
		}
	}
	kept, _ := os.ReadFile(filepath.Join(root, "kept", "app.yaml"))
	if !strings.Contains(string(kept), "keep old-free-pro in this text") || strings.Contains(string(kept), "model: old-free") {
		t.Fatalf("only model values change:\n%s", kept)
	}
	after, _ := os.ReadFile(brokenYAML)
	if string(after) != brokenSrc {
		t.Fatal("an agent that no longer compiles must be left exactly as it was")
	}
	dr, _ := os.ReadFile(draft)
	if !strings.Contains(string(dr), "model: new-model") {
		t.Fatalf("a draft gets the new model too:\n%s", dr)
	}
	if b, _ := os.ReadFile(userDraft); !strings.Contains(string(b), "model: new-model") {
		t.Fatalf("a draft kept under its owner gets the new model too:\n%s", b)
	}
	if kept, _ := filepath.Glob(filepath.Join(root, ".retired-models", "*", ".drafts", "u1", "d2", "app.yaml")); len(kept) != 1 {
		t.Fatal("the owner's draft is kept aside under its own path")
	}
	saved, _ := filepath.Glob(filepath.Join(root, ".retired-models", "*", "kept", "app.yaml"))
	if len(saved) != 1 {
		t.Fatal("the previous app.yaml is kept aside")
	}
	if b, _ := os.ReadFile(saved[0]); !strings.Contains(string(b), "model: old-free") {
		t.Fatal("the kept copy is the previous file")
	}
	again := string(kept)
	d.retireModels(ctx)
	if b, _ := os.ReadFile(filepath.Join(root, "kept", "app.yaml")); string(b) != again {
		t.Fatal("a second boot changes nothing")
	}
}
