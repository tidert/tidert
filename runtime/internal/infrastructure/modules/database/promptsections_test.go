package database

import (
	"context"
	"strings"
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/appmgr"
	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
	domainmodule "github.com/tidert/tidert/runtime/internal/domain/module"
)

type promptTestAppMgr struct {
	apps map[string]*appmgr.RuntimeApp
}

func (f *promptTestAppMgr) Install(context.Context, string, string) (*appmgr.App, error) {
	return nil, nil
}
func (f *promptTestAppMgr) InstallWithOpts(context.Context, string, string, appmgr.InstallOpts) (*appmgr.App, error) {
	return nil, nil
}
func (f *promptTestAppMgr) Promote(context.Context, string, string) (*appmgr.App, error) {
	return nil, nil
}
func (f *promptTestAppMgr) Upgrade(context.Context, string, string, string) (*appmgr.App, error) {
	return nil, nil
}
func (f *promptTestAppMgr) Uninstall(context.Context, string, bool) error        { return nil }
func (f *promptTestAppMgr) Enable(context.Context, string) error                 { return nil }
func (f *promptTestAppMgr) Disable(context.Context, string) error                { return nil }
func (f *promptTestAppMgr) SetBYOK(context.Context, string, bool) error          { return nil }
func (f *promptTestAppMgr) SetAppPieces(context.Context, string, []string) error { return nil }
func (f *promptTestAppMgr) SetDisplayName(context.Context, string, string) error { return nil }
func (f *promptTestAppMgr) Reload(context.Context, string) error                 { return nil }
func (f *promptTestAppMgr) CheckUpdate(context.Context, string, string) (*appmgr.UpdateInfo, error) {
	return nil, nil
}
func (f *promptTestAppMgr) List(context.Context, bool) ([]appmgr.App, error) { return nil, nil }
func (f *promptTestAppMgr) BrokenApps() []appmgr.BrokenApp                   { return nil }
func (f *promptTestAppMgr) ReconcileHubApps(context.Context)                 {}
func (f *promptTestAppMgr) RefreshVersionCache(context.Context)              {}
func (f *promptTestAppMgr) ListDisabled(context.Context) ([]appmgr.App, error) {
	return nil, nil
}
func (f *promptTestAppMgr) GetApp(_ context.Context, appID string) (*appmgr.App, error) {
	if app, ok := f.apps[appID]; ok && app != nil {
		return app.Meta, nil
	}
	return nil, appmgr.ErrAppNotFound
}
func (f *promptTestAppMgr) Get(_ context.Context, appID string) (*appmgr.RuntimeApp, error) {
	if app, ok := f.apps[appID]; ok {
		return app, nil
	}
	return nil, appmgr.ErrAppNotFound
}
func (f *promptTestAppMgr) GetManifest(_ context.Context, appID string) (*schema.AppDefinition, error) {
	if app, ok := f.apps[appID]; ok && app != nil {
		return app.Definition, nil
	}
	return nil, appmgr.ErrAppNotFound
}
func (f *promptTestAppMgr) Bootstrap(context.Context) error { return nil }

func appWithDatabaseConfig(appID string, cfg map[string]any) *appmgr.RuntimeApp {
	return &appmgr.RuntimeApp{
		Meta: &appmgr.App{AppID: appID, Enabled: true},
		Definition: &schema.AppDefinition{
			App: schema.AppMeta{AppID: appID, Name: appID, Version: "1.0"},
			Tools: &schema.ToolsBlock{Modules: map[string]schema.ModuleBlock{
				"database": {Config: cfg},
			}},
		},
	}
}

func TestPromptSections_DescribesConfiguredDatabaseAndAllowedTables(t *testing.T) {
	apps := &promptTestAppMgr{apps: map[string]*appmgr.RuntimeApp{
		"app-1": appWithDatabaseConfig("app-1", map[string]any{
			"databases": []map[string]any{{
				"name": "shop_db",
				"kind": "postgres",
				"dsn":  "postgres://x",
				"security": map[string]any{
					"mode":           "read_only",
					"allowed_tables": []string{"orders", "customers"},
				},
				"schema": map[string]any{
					"tables": map[string]any{
						"orders": map[string]any{"description": "Customer purchase orders"},
					},
				},
			}},
		}),
	}}
	Setup(apps)
	defer Setup(nil)

	m := New()
	secs := m.PromptSections(domainmodule.PromptScope{AppID: "app-1"})
	if len(secs) != 1 {
		t.Fatalf("expected 1 prompt section, got %d", len(secs))
	}
	content := secs[0].Content
	for _, want := range []string{"shop_db", "postgres", "orders", "customers", "read-only", "Customer purchase orders"} {
		if !strings.Contains(content, want) {
			t.Errorf("prompt section missing %q, got:\n%s", want, content)
		}
	}
}

func TestPromptSections_NoDatabaseConfigYieldsNoSections(t *testing.T) {
	apps := &promptTestAppMgr{apps: map[string]*appmgr.RuntimeApp{
		"app-2": {
			Meta: &appmgr.App{AppID: "app-2", Enabled: true},
			Definition: &schema.AppDefinition{
				App:   schema.AppMeta{AppID: "app-2", Name: "app-2", Version: "1.0"},
				Tools: &schema.ToolsBlock{Modules: map[string]schema.ModuleBlock{}},
			},
		},
	}}
	Setup(apps)
	defer Setup(nil)

	m := New()
	if secs := m.PromptSections(domainmodule.PromptScope{AppID: "app-2"}); len(secs) != 0 {
		t.Fatalf("expected no prompt sections without a database config, got %d", len(secs))
	}
}

func TestPromptSections_ReflectsLiveConfigChangeWithoutRestart(t *testing.T) {
	apps := &promptTestAppMgr{apps: map[string]*appmgr.RuntimeApp{
		"app-3": appWithDatabaseConfig("app-3", map[string]any{
			"databases": []map[string]any{{"name": "old_db", "kind": "postgres", "dsn": "postgres://x"}},
		}),
	}}
	Setup(apps)
	defer Setup(nil)

	m := New()
	first := m.PromptSections(domainmodule.PromptScope{AppID: "app-3"})
	if len(first) != 1 || !strings.Contains(first[0].Content, "old_db") {
		t.Fatalf("expected initial section to mention old_db, got: %+v", first)
	}

	// Simulate a developer editing the DB connection in the builder and the
	// app manager reloading its in-memory snapshot - the exact same
	// mechanism pieces/mcp already rely on (appmgr.Reload -> swapSnapshot).
	// PromptSections must not cache anything of its own across calls: an
	// already-open session's very next turn (which calls BuildFor -> Gather
	// -> PromptSections fresh, per runtime/context/wiring/builder.go) has to
	// see the change without a daemon restart.
	apps.apps["app-3"] = appWithDatabaseConfig("app-3", map[string]any{
		"databases": []map[string]any{{"name": "new_db", "kind": "mysql", "dsn": "mysql://y"}},
	})

	second := m.PromptSections(domainmodule.PromptScope{AppID: "app-3"})
	if len(second) != 1 {
		t.Fatalf("expected 1 section after the live config change, got %d", len(second))
	}
	if strings.Contains(second[0].Content, "old_db") {
		t.Errorf("stale old_db still present after live config change: %s", second[0].Content)
	}
	if !strings.Contains(second[0].Content, "new_db") || !strings.Contains(second[0].Content, "mysql") {
		t.Errorf("expected new_db/mysql after live config change, got: %s", second[0].Content)
	}
}

func TestPromptSections_AllowRawDSNAloneMentionsAdHocConnect(t *testing.T) {
	apps := &promptTestAppMgr{apps: map[string]*appmgr.RuntimeApp{
		"app-raw": appWithDatabaseConfig("app-raw", map[string]any{
			"allow_raw_dsn": true,
		}),
	}}
	Setup(apps)
	defer Setup(nil)

	m := New()
	secs := m.PromptSections(domainmodule.PromptScope{AppID: "app-raw"})
	if len(secs) != 1 {
		t.Fatalf("expected 1 prompt section for allow_raw_dsn alone, got %d", len(secs))
	}
	content := secs[0].Content
	for _, want := range []string{"connect", "kind", "dsn", "postgres://", "mysql://", "mongodb://", "redis://"} {
		if !strings.Contains(content, want) {
			t.Errorf("ad-hoc section missing %q, got:\n%s", want, content)
		}
	}
}

func TestPromptSections_NoAllowRawDSNAndNoDatabasesYieldsNoSections(t *testing.T) {
	apps := &promptTestAppMgr{apps: map[string]*appmgr.RuntimeApp{
		"app-none": appWithDatabaseConfig("app-none", map[string]any{
			"allow_raw_dsn": false,
		}),
	}}
	Setup(apps)
	defer Setup(nil)

	m := New()
	if secs := m.PromptSections(domainmodule.PromptScope{AppID: "app-none"}); len(secs) != 0 {
		t.Fatalf("expected no prompt sections with neither databases nor allow_raw_dsn, got %d", len(secs))
	}
}

func TestPromptSections_NoSetupYieldsNoSections(t *testing.T) {
	Setup(nil)
	m := New()
	if secs := m.PromptSections(domainmodule.PromptScope{AppID: "app-1"}); len(secs) != 0 {
		t.Fatalf("expected no prompt sections when Setup was never called, got %d", len(secs))
	}
}
