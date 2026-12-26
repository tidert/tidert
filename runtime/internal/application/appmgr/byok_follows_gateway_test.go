package appmgr_test

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/tidert/tidert/runtime/internal/application/appmgr"
	"github.com/tidert/tidert/runtime/internal/application/compiler"
	"github.com/tidert/tidert/runtime/internal/application/compiler/catalog"
	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/db"
	"github.com/tidert/tidert/runtime/pkg/module"
)

func managerOn(t *testing.T, dbPath, root string, noGateway bool) appmgr.Manager {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(gdb); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := gdb.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	c := compiler.New().WithSources(catalog.RegistrySource{Registry: module.Default}, catalog.DirSource{Dir: repoManifestsDir(t)})
	m, err := appmgr.New(appmgr.Config{
		DB: gdb, Root: root, Compiler: c, NoGateway: noGateway,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func byokOf(t *testing.T, m appmgr.Manager, id string) bool {
	t.Helper()
	meta, err := m.GetApp(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return meta.BYOK
}

func TestAutomaticBYOKFollowsTheGatewayOnReinstall(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath, root := filepath.Join(dir, "apps.sqlite"), filepath.Join(dir, "apps")
	src := filepath.Join(dir, "src", "chat")
	writeMinimalApp(t, src, "chat", nil)

	if _, err := managerOn(t, dbPath, root, true).Install(ctx, src, ""); err != nil {
		t.Fatal(err)
	}
	if !byokOf(t, managerOn(t, dbPath, root, true), "chat") {
		t.Fatal("an app naming its own key on a daemon with no gateway must use its own keys")
	}

	withGateway := managerOn(t, dbPath, root, false)
	if _, err := withGateway.Install(ctx, src, ""); err != nil {
		t.Fatal(err)
	}
	if byokOf(t, withGateway, "chat") {
		t.Fatal("once the daemon has a gateway, an automatic choice must move to the gateway")
	}

	if err := withGateway.SetBYOK(ctx, "chat", true); err != nil {
		t.Fatal(err)
	}
	if _, err := withGateway.Install(ctx, src, ""); err != nil {
		t.Fatal(err)
	}
	if !byokOf(t, withGateway, "chat") {
		t.Fatal("a choice the user made must survive a reinstall")
	}
}
