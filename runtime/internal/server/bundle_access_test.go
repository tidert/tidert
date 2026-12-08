package server

import (
	"context"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/config"
)

func ctxAs(userID string, roles ...string) context.Context {
	ctx := context.WithValue(context.Background(), userKey{}, userID)
	return withClaims(ctx, &VerifierClaims{UserID: userID, Roles: roles})
}

func daemonWithAuth(enabled bool) *Daemon {
	return &Daemon{cfg: &config.Config{Auth: config.Auth{Enabled: enabled}}}
}

func TestReadAppSource_OwnerOnly(t *testing.T) {
	d := daemonWithAuth(true)
	app := &appmgr.App{AppID: "demo", OwnerUserID: "alice"}

	if !d.canReadAppSource(ctxAs("alice"), app) {
		t.Error("the owner must be able to open their own app")
	}
	if d.canReadAppSource(ctxAs("bob"), app) {
		t.Error("another user must not read someone else's source")
	}
	if d.canReadAppSource(ctxAs(""), app) {
		t.Error("an anonymous caller must not read app source")
	}
	if d.canReadAppSource(ctxAs("anonymous"), app) {
		t.Error("the anonymous placeholder must not read app source")
	}
}

func TestReadAppSource_AdminReachesAnyApp(t *testing.T) {
	d := daemonWithAuth(true)
	app := &appmgr.App{AppID: "demo", OwnerUserID: "alice"}

	if !d.canReadAppSource(ctxAs("carol", "admin"), app) {
		t.Error("an admin must be able to open any app")
	}
	if !d.canReadAppSource(ctxAs("carol", "ADMIN"), app) {
		t.Error("the admin role must match whatever its case")
	}
	if d.canReadAppSource(ctxAs("carol", "editor"), app) {
		t.Error("a non-admin role must not be enough")
	}
}

func TestReadAppSource_OwnerlessAppNeedsAdmin(t *testing.T) {
	d := daemonWithAuth(true)
	builtin := &appmgr.App{AppID: "fluxrt-docs"}

	if d.canReadAppSource(ctxAs("alice"), builtin) {
		t.Error("an app with no owner must not fall to whoever asks first")
	}
	if !d.canReadAppSource(ctxAs("carol", "admin"), builtin) {
		t.Error("an admin must still reach an ownerless app")
	}
}

func TestReadAppSource_SingleUserDaemonStaysOpen(t *testing.T) {
	d := daemonWithAuth(false)
	app := &appmgr.App{AppID: "demo", OwnerUserID: "alice"}

	if !d.canReadAppSource(context.Background(), app) {
		t.Error("with auth off there is one user and nothing to protect them from")
	}
}

func TestReadAppSource_NilAppIsRefused(t *testing.T) {
	if daemonWithAuth(true).canReadAppSource(ctxAs("alice", "admin"), nil) {
		t.Error("a missing app must never read as readable")
	}
}
