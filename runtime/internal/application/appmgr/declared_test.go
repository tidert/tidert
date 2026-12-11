package appmgr_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gorm.io/gorm"

	"github.com/tidert/tidert/runtime/internal/application/appmgr"
	"github.com/tidert/tidert/runtime/internal/application/compiler"
	"github.com/tidert/tidert/runtime/internal/application/compiler/catalog"
	"github.com/tidert/tidert/runtime/pkg/module"
)

func declaringManager(t *testing.T, gdb *gorm.DB, root string, dirs ...string) appmgr.Manager {
	t.Helper()
	m, err := appmgr.New(appmgr.Config{
		DB: gdb, Root: root, Install: dirs, Builtins: &[]string{},
		Compiler: compiler.New().WithSources(catalog.RegistrySource{Registry: module.Default}, catalog.DirSource{Dir: repoManifestsDir(t)}),
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestDeclaredApps_InstalledAndFollowedAtEveryStart(t *testing.T) {
	_, root, gdb := newTestManager(t)
	dir := filepath.Join(t.TempDir(), "declared")
	writeMinimalApp(t, dir, "declared", nil)
	ctx := context.Background()

	m := declaringManager(t, gdb, root, dir)
	if err := m.Bootstrap(ctx); err != nil {
		t.Fatal(err)
	}
	app, err := m.GetApp(ctx, "declared")
	if err != nil {
		t.Fatal(err)
	}
	if app.OwnerUserID != "" {
		t.Fatalf("a declared app belongs to the host, not to %q", app.OwnerUserID)
	}

	raw, err := os.ReadFile(filepath.Join(dir, "app.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "app.yaml"), []byte(strings.Replace(string(raw), "system_prompt: hi", "system_prompt: hello again", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	m = declaringManager(t, gdb, root, dir)
	if err := m.Bootstrap(ctx); err != nil {
		t.Fatal(err)
	}
	def, err := m.GetManifest(ctx, "declared")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(def.Agents[0].SystemPrompt); got != "hello again" {
		t.Fatalf("the next start serves the declared files, got %q", got)
	}
}

func TestDeclaredApps_ABrokenOneStopsTheStart(t *testing.T) {
	_, root, gdb := newTestManager(t)
	err := declaringManager(t, gdb, root, filepath.Join(t.TempDir(), "missing")).Bootstrap(context.Background())
	if !errors.Is(err, appmgr.ErrDeclaredApp) {
		t.Fatalf("a declared app that cannot be installed is an error: %v", err)
	}
}

func TestDeclaredApps_AUserCannotReplaceOne(t *testing.T) {
	_, root, gdb := newTestManager(t)
	dir, other := filepath.Join(t.TempDir(), "declared"), filepath.Join(t.TempDir(), "declared")
	writeMinimalApp(t, dir, "declared", nil)
	writeMinimalApp(t, other, "declared", nil)
	ctx := context.Background()
	m := declaringManager(t, gdb, root, dir)
	if err := m.Bootstrap(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := m.InstallWithOpts(ctx, other, "", appmgr.InstallOpts{OwnerUserID: "mallory"}); !errors.Is(err, appmgr.ErrAppForbidden) {
		t.Fatalf("a user replaced a declared app: %v", err)
	}
}
