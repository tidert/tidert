package server

import (
	"context"
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/appmgr"
	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
	"github.com/tidert/tidert/runtime/internal/application/hooks"
)

type swappableApps struct {
	appmgr.Manager
	app *appmgr.RuntimeApp
}

func (s *swappableApps) Get(context.Context, string) (*appmgr.RuntimeApp, error) { return s.app, nil }

func appWithHook(hookID string) *appmgr.RuntimeApp {
	return &appmgr.RuntimeApp{
		Definition: &schema.AppDefinition{
			App: schema.AppMeta{AppID: "a1"},
			Runtime: &schema.RuntimeBlock{
				Hooks: []schema.Hook{{
					ID:        hookID,
					On:        schema.HookEventTurnEnd,
					Condition: schema.HookCondition{Type: schema.CondAlways},
					Action:    schema.HookAction{Type: schema.ActionLog, Params: map[string]any{"message": "x"}},
				}},
			},
		},
	}
}

// Reproduces the h14 live-test finding: ForApp caches the built *hooks.Engine
// per app_id and never refreshed it - editing an app's hooks and redeploying
// (install/upgrade) kept the daemon running the ORIGINAL hook set for the
// rest of its life. Live-confirmed: three consecutive edits to the same
// hook's condition, each reinstalled, each verified present in the compiled
// app.yaml/.frc, all evaluated against the FIRST version until the daemon
// was restarted. forgetApp (already called by install/upgrade) now also
// clears this cache.
func TestHookSource_InvalidateDropsStaleCachedEngine(t *testing.T) {
	apps := &swappableApps{app: appWithHook("v1")}
	src := newHookSource(apps, hooks.ActionDeps{})

	eng1 := src.ForApp("a1")
	if eng1 == nil || len(eng1.Hooks) != 1 || eng1.Hooks[0].ID != "v1" {
		t.Fatalf("first ForApp = %+v, want the v1 hook", eng1)
	}

	// The app gets edited and redeployed - a different hook definition is
	// now what's actually installed. Without invalidation, ForApp must still
	// return the stale cached engine - that's the bug this test pins down.
	apps.app = appWithHook("v2")
	stale := src.ForApp("a1")
	if stale.Hooks[0].ID != "v1" {
		t.Fatalf("stale ForApp = %+v, want the cached v1 hook (sanity check on the cache itself)", stale)
	}

	src.invalidate("a1")
	eng2 := src.ForApp("a1")
	if eng2 == nil || len(eng2.Hooks) != 1 || eng2.Hooks[0].ID != "v2" {
		t.Fatalf("after invalidate, ForApp = %+v, want the v2 hook - stale cache never refreshed", eng2)
	}
}
