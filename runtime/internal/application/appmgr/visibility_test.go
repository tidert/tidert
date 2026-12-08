package appmgr_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
)

func writeVisApp(t *testing.T, appID string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), appID)
	writeMinimalApp(t, dir, appID, nil)
	return dir
}

func TestInstallOpts_DebugHiddenFromOtherUser(t *testing.T) {
	m, _, _ := newTestManager(t)
	ctx := context.Background()
	src := writeVisApp(t, "dbg-app")
	meta, err := m.InstallWithOpts(ctx, src, "", appmgr.InstallOpts{
		Visibility:  appmgr.VisibilityDebug,
		OwnerUserID: "alice",
		Origin:      appmgr.OriginStudio,
	})
	if err != nil {
		t.Fatalf("debug install: %v", err)
	}
	if meta.Visibility != appmgr.VisibilityDebug || meta.OwnerUserID != "alice" {
		t.Fatalf("meta=%+v", meta)
	}
	if !appmgr.VisibleToCaller(meta, "alice") {
		t.Fatal("owner must see debug app")
	}
	if appmgr.VisibleToCaller(meta, "bob") {
		t.Fatal("other user must not see debug app")
	}
}

func TestInstallOpts_DebugCannotOverwriteProduction(t *testing.T) {
	m, _, _ := newTestManager(t)
	ctx := context.Background()
	src := writeVisApp(t, "prod-app")
	if _, err := m.Install(ctx, src, ""); err != nil {
		t.Fatal(err)
	}
	_, err := m.InstallWithOpts(ctx, src, "", appmgr.InstallOpts{
		Visibility:  appmgr.VisibilityDebug,
		OwnerUserID: "alice",
		Origin:      appmgr.OriginStudio,
	})
	if !errors.Is(err, appmgr.ErrAppConflict) {
		t.Fatalf("want ErrAppConflict, got %v", err)
	}
}

func TestPromote_DebugToProduction(t *testing.T) {
	m, _, _ := newTestManager(t)
	ctx := context.Background()
	src := writeVisApp(t, "promo-app")
	if _, err := m.InstallWithOpts(ctx, src, "", appmgr.InstallOpts{
		Visibility:  appmgr.VisibilityDebug,
		OwnerUserID: "alice",
		Origin:      appmgr.OriginStudio,
	}); err != nil {
		t.Fatal(err)
	}
	out, err := m.Promote(ctx, "promo-app", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if out.Visibility != appmgr.VisibilityProduction {
		t.Fatalf("visibility=%q", out.Visibility)
	}
	if out.OwnerUserID != "alice" {
		t.Fatalf("owner should be kept for mine lists, got %q", out.OwnerUserID)
	}
	if !appmgr.VisibleToCaller(out, "alice") {
		t.Fatal("owner must still see their own app after promote")
	}
	if appmgr.VisibleToCaller(out, "bob") {
		t.Fatal("an owned production app is private by default - a stranger must not see it after promote")
	}

	src2 := writeVisApp(t, "promo2")
	if _, err := m.InstallWithOpts(ctx, src2, "", appmgr.InstallOpts{
		Visibility: appmgr.VisibilityDebug, OwnerUserID: "alice", Origin: appmgr.OriginStudio,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Promote(ctx, "promo2", "bob"); !errors.Is(err, appmgr.ErrAppForbidden) {
		t.Fatalf("want forbidden, got %v", err)
	}
}

func readVisibilityMarker(t *testing.T, root, appID string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, appID, ".fluxrt", "visibility"))
	if err != nil {
		t.Fatalf("read marker: %v", err)
	}
	return string(b)
}

func TestInstallOpts_DebugWritesVisibilityMarkerForBackgroundToRead(t *testing.T) {
	m, root, _ := newTestManager(t)
	ctx := context.Background()
	src := writeVisApp(t, "dbg-marker")
	if _, err := m.InstallWithOpts(ctx, src, "", appmgr.InstallOpts{
		Visibility:  appmgr.VisibilityDebug,
		OwnerUserID: "alice",
		Origin:      appmgr.OriginStudio,
	}); err != nil {
		t.Fatalf("debug install: %v", err)
	}
	if got := readVisibilityMarker(t, root, "dbg-marker"); got != appmgr.VisibilityDebug {
		t.Fatalf("marker = %q, want %q", got, appmgr.VisibilityDebug)
	}
}

func TestPromote_UpdatesVisibilityMarkerToProduction(t *testing.T) {
	m, root, _ := newTestManager(t)
	ctx := context.Background()
	src := writeVisApp(t, "promo-marker")
	if _, err := m.InstallWithOpts(ctx, src, "", appmgr.InstallOpts{
		Visibility:  appmgr.VisibilityDebug,
		OwnerUserID: "alice",
		Origin:      appmgr.OriginStudio,
	}); err != nil {
		t.Fatal(err)
	}
	if got := readVisibilityMarker(t, root, "promo-marker"); got != appmgr.VisibilityDebug {
		t.Fatalf("pre-promote marker = %q, want debug", got)
	}
	if _, err := m.Promote(ctx, "promo-marker", "alice"); err != nil {
		t.Fatalf("promote: %v", err)
	}
	if got := readVisibilityMarker(t, root, "promo-marker"); got != appmgr.VisibilityProduction {
		t.Fatalf("post-promote marker = %q, want production — a stale marker would leave telegram/discord/rss/whatsapp unarmed forever", got)
	}
}

func TestLegacyInstall_WritesProductionMarker(t *testing.T) {
	m, root, _ := newTestManager(t)
	src := writeVisApp(t, "legacy-marker")
	if _, err := m.Install(context.Background(), src, ""); err != nil {
		t.Fatal(err)
	}
	if got := readVisibilityMarker(t, root, "legacy-marker"); got != appmgr.VisibilityProduction {
		t.Fatalf("marker = %q, want production", got)
	}
}

func TestVisibleToCaller_OwnedProductionAppIsPrivateByDefault(t *testing.T) {
	app := &appmgr.App{AppID: "x", Visibility: appmgr.VisibilityProduction, OwnerUserID: "alice"}
	if !appmgr.VisibleToCaller(app, "alice") {
		t.Fatal("owner must see their own production app")
	}
	if appmgr.VisibleToCaller(app, "bob") {
		t.Fatal("a stranger must not see an owned production app by default")
	}
	if appmgr.VisibleToCaller(app, "") {
		t.Fatal("an anonymous caller must not see an owned production app")
	}
}

func TestVisibleToCaller_LegacyPublicGrandfathersOldApps(t *testing.T) {
	app := &appmgr.App{AppID: "x", Visibility: appmgr.VisibilityProduction, OwnerUserID: "alice", LegacyPublic: true}
	if !appmgr.VisibleToCaller(app, "bob") {
		t.Fatal("a legacy_public app must stay visible to everyone, same as before the fix")
	}
}

func TestVisibleToCaller_UnownedProductionAppStaysPublic(t *testing.T) {
	app := &appmgr.App{AppID: "chat", Visibility: appmgr.VisibilityProduction, OwnerUserID: ""}
	if !appmgr.VisibleToCaller(app, "bob") {
		t.Fatal("a builtin (no owner) app must stay visible to everyone")
	}
	if !appmgr.VisibleToCaller(app, "") {
		t.Fatal("a builtin (no owner) app must stay visible to anonymous callers too")
	}
}

func TestLegacyInstall_DefaultsProduction(t *testing.T) {
	m, _, _ := newTestManager(t)
	src := writeVisApp(t, "legacy-app")
	meta, err := m.Install(context.Background(), src, "")
	if err != nil {
		t.Fatal(err)
	}
	if meta.Visibility != appmgr.VisibilityProduction {
		t.Fatalf("legacy Install must be production, got %q", meta.Visibility)
	}
}
