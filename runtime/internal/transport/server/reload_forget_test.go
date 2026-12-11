package server

import (
	"context"
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/appmgr"
)

type reloadMgr struct {
	appmgr.Manager
	reloaded string
}

func (m *reloadMgr) GetApp(_ context.Context, appID string) (*appmgr.App, error) {
	return &appmgr.App{AppID: appID, OwnerUserID: "owner"}, nil
}

func (m *reloadMgr) Reload(_ context.Context, appID string) error {
	m.reloaded = appID
	return nil
}

// reload_app must drop the per-app caches like the HTTP reload route: an edit
// that keeps the app version otherwise keeps the tool list built before it.
func TestReloadToolForgetsAppCaches(t *testing.T) {
	mgr := &reloadMgr{}
	forgotten := ""
	a := appReloaderAdapter{mgr: mgr, forget: func(id string) { forgotten = id }}
	if err := a.ReloadOwned(context.Background(), "my-agent", "owner"); err != nil {
		t.Fatal(err)
	}
	if mgr.reloaded != "my-agent" || forgotten != "my-agent" {
		t.Fatalf("reloaded=%q forgotten=%q", mgr.reloaded, forgotten)
	}
	forgotten = ""
	if err := a.ReloadOwned(context.Background(), "my-agent", "someone-else"); err == nil || forgotten != "" {
		t.Fatal("a non-owner must neither reload nor touch the caches")
	}
}
