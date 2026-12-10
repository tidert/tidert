package appmgr_test

import (
	"context"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

// An upgrade has to know where to fetch from, and the client cannot tell it:
// the daemon never reported an app's install URI, so every "Update" button
// posted an empty source and came back with "appmgr: bad source: empty
// source". Recording the source at install time and reusing it is what makes
// the button work.

func TestInstallRecordsItsSource(t *testing.T) {
	m, _, gdb := newTestManager(t)
	dir := t.TempDir() + "/recapp"
	writeMinimalApp(t, dir, "recapp", nil)

	if _, err := m.Install(context.Background(), dir, ""); err != nil {
		t.Fatalf("install: %v", err)
	}

	var row models.App
	if err := gdb.First(&row, "app_id = ?", "recapp").Error; err != nil {
		t.Fatalf("load row: %v", err)
	}
	if row.Source != dir {
		t.Fatalf("source = %q, want %q", row.Source, dir)
	}
}

func TestUpgradeWithoutSourceReusesTheRecordedOne(t *testing.T) {
	m, _, gdb := newTestManager(t)
	dir := t.TempDir() + "/upapp"
	writeMinimalApp(t, dir, "upapp", nil)

	if _, err := m.Install(context.Background(), dir, ""); err != nil {
		t.Fatalf("install: %v", err)
	}
	// The caller knows the app id and nothing else - exactly what the Update
	// button has.
	if _, err := m.Upgrade(context.Background(), "upapp", "", ""); err != nil {
		t.Fatalf("upgrade with no source: %v", err)
	}

	var row models.App
	if err := gdb.First(&row, "app_id = ?", "upapp").Error; err != nil {
		t.Fatalf("load row: %v", err)
	}
	if row.Source != dir {
		t.Fatalf("source after upgrade = %q, want %q", row.Source, dir)
	}
}

func TestUpgradeOfARowWithoutSourceSaysHowToReinstall(t *testing.T) {
	m, _, gdb := newTestManager(t)
	dir := t.TempDir() + "/legacy"
	writeMinimalApp(t, dir, "legacy", nil)
	if _, err := m.Install(context.Background(), dir, ""); err != nil {
		t.Fatalf("install: %v", err)
	}
	if err := gdb.Model(&models.App{}).Where("app_id = ?", "legacy").Update("source", "").Error; err != nil {
		t.Fatalf("blank the source: %v", err)
	}
	_, err := m.Upgrade(context.Background(), "legacy", "", "")
	if err == nil || !strings.Contains(err.Error(), "install it again from its folder") {
		t.Fatalf("upgrade without any source = %v, want a refusal that says how to reinstall", err)
	}
}
