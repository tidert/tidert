package appmgr_test

import (
	"context"
	"errors"
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/appmgr"
	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

// A built-in ships with the daemon and is shared by every account: one
// ownerless row that everyone sees. A user deploying their own app over a
// built-in's id would change the app for ALL users, so it must be refused.
// The owner-based checks miss it because a built-in's OwnerUserID is "".
func TestInstallOpts_BuiltinCannotBeOverwrittenByUser(t *testing.T) {
	m, _, db := newTestManager(t)
	ctx := context.Background()

	// Seed a shared built-in row the way the daemon provisions one.
	if err := db.Create(&models.App{
		AppID:   "chat",
		Version: "0.1.0",
		Enabled: true,
		Source:  "builtin://chat",
	}).Error; err != nil {
		t.Fatalf("seed builtin: %v", err)
	}

	// A user deploy over the built-in's id (a non-builtin source) is refused.
	src := writeVisApp(t, "chat")
	_, err := m.InstallWithOpts(ctx, src, "", appmgr.InstallOpts{
		Visibility:  appmgr.VisibilityProduction,
		OwnerUserID: "bob",
		Origin:      appmgr.OriginStudio,
	})
	if !errors.Is(err, appmgr.ErrAppForbidden) {
		t.Fatalf("user deploy over a built-in must be forbidden, got %v", err)
	}

	// The refused deploy must not have taken ownership or changed the source.
	after, err := m.GetApp(ctx, "chat")
	if err != nil {
		t.Fatal(err)
	}
	if after.OwnerUserID != "" {
		t.Fatalf("a refused deploy must not have taken ownership, got %+v", after)
	}
}

func TestInstallOpts_ProductionCannotBeHijackedByReinstall(t *testing.T) {
	m, _, _ := newTestManager(t)
	ctx := context.Background()
	src := writeVisApp(t, "shared-app")

	alice, err := m.InstallWithOpts(ctx, src, "", appmgr.InstallOpts{
		Visibility:  appmgr.VisibilityProduction,
		OwnerUserID: "alice",
		Origin:      appmgr.OriginHub,
	})
	if err != nil {
		t.Fatalf("alice install: %v", err)
	}
	if alice.OwnerUserID != "alice" || alice.PublisherUserID != "alice" {
		t.Fatalf("first install must set owner and publisher to alice, got %+v", alice)
	}

	_, err = m.InstallWithOpts(ctx, src, "", appmgr.InstallOpts{
		Visibility:  appmgr.VisibilityProduction,
		OwnerUserID: "bob",
		Origin:      appmgr.OriginHub,
	})
	if !errors.Is(err, appmgr.ErrAppForbidden) {
		t.Fatalf("bob reinstalling alice's production app must be forbidden, got %v", err)
	}

	after, err := m.GetApp(ctx, "shared-app")
	if err != nil {
		t.Fatal(err)
	}
	if after.OwnerUserID != "alice" || after.PublisherUserID != "alice" {
		t.Fatalf("a refused reinstall must not have changed ownership, got %+v", after)
	}
}

func TestInstallOpts_PublisherCanAlwaysReinstallOwnApp(t *testing.T) {
	m, _, _ := newTestManager(t)
	ctx := context.Background()
	src := writeVisApp(t, "own-app")

	if _, err := m.InstallWithOpts(ctx, src, "", appmgr.InstallOpts{
		Visibility:  appmgr.VisibilityProduction,
		OwnerUserID: "alice",
		Origin:      appmgr.OriginHub,
	}); err != nil {
		t.Fatalf("first install: %v", err)
	}

	updated, err := m.InstallWithOpts(ctx, src, "", appmgr.InstallOpts{
		Visibility:  appmgr.VisibilityProduction,
		OwnerUserID: "alice",
		Origin:      appmgr.OriginHub,
	})
	if err != nil {
		t.Fatalf("publisher's own reinstall must succeed, got %v", err)
	}
	if updated.PublisherUserID != "alice" {
		t.Fatalf("publisher identity must survive reinstall, got %q", updated.PublisherUserID)
	}
}
