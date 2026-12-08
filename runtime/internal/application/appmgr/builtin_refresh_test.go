package appmgr

import (
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

// Desktop seeded a built-in only when it was missing, so a machine that already
// had the apps never saw a newer one however new the daemon it ran. Production
// compared versions and looked current; a fresh desktop release did not.

func TestBuiltinRefresh_OutdatedVersionIsReinstalled(t *testing.T) {
	m := &gormManager{}
	name := "chat"
	row := &models.App{AppID: name, Version: "0.0.1", Enabled: true, Source: "builtin://chat"}
	if !m.builtinNeedsRefresh(row, name) {
		t.Fatal("an older installed version must be refreshed")
	}
}

func TestBuiltinRefresh_CurrentVersionIsLeftAlone(t *testing.T) {
	m := &gormManager{}
	name := "chat"
	row := &models.App{AppID: name, Version: builtinVersion(name), Enabled: true, Source: "builtin://chat"}
	if m.builtinNeedsRefresh(row, name) {
		t.Fatal("an up-to-date app must not be reinstalled on every start")
	}
}

func TestBuiltinRefresh_LegacyRowWithNoSourceStillFollowsTheDaemon(t *testing.T) {
	// Rows written before the source column existed carry none; they are ours.
	m := &gormManager{}
	name := "chat"
	row := &models.App{AppID: name, Version: "0.0.1", Enabled: true}
	if !m.builtinNeedsRefresh(row, name) {
		t.Fatal("a legacy row must still be brought up to the shipped version")
	}
}

func TestBuiltinRefresh_AnAppInstalledElsewhereKeepsTheUsersChoice(t *testing.T) {
	m := &gormManager{}
	name := "chat"
	row := &models.App{AppID: name, Version: "0.0.1", Enabled: true, Source: "hub://fluxrt/chat"}
	if m.builtinNeedsRefresh(row, name) {
		t.Fatal("an app the user installed from the Hub must not be overwritten")
	}
}

func TestBuiltinRefresh_ADisabledBuiltinAtCurrentVersionStaysDisabled(t *testing.T) {
	m := &gormManager{}
	name := "chat"
	row := &models.App{AppID: name, Version: builtinVersion(name), Enabled: false, Source: "builtin://chat"}
	if m.builtinNeedsRefresh(row, name) {
		t.Fatal("a user-disabled built-in must not be reinstalled just because it's disabled - Install() would silently re-enable it")
	}
}
