package appmgr_test

import (
	"context"
	"errors"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
)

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
