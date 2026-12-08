package server

import (
	"context"
	"sort"
	"sync"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/policy"
	domainmodule "github.com/fluxrt/fluxrt/runtime/internal/domain/module"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/pkg/module"
)

type fakeModule struct {
	mf domainmodule.Manifest
}

func newFakeModule(id string, tools ...tool.Spec) *fakeModule {
	return &fakeModule{mf: domainmodule.Manifest{
		ID:      id,
		Version: "1.0.0",
		Tools:   tools,
		SupportedPlatforms: []domainmodule.Platform{
			domainmodule.PlatformLinux,
			domainmodule.PlatformMacOS,
			domainmodule.PlatformWindows,
		},
	}}
}

func (f *fakeModule) Manifest() domainmodule.Manifest            { return f.mf }
func (f *fakeModule) Init(context.Context, map[string]any) error { return nil }
func (f *fakeModule) Start(context.Context) error                { return nil }
func (f *fakeModule) Stop(context.Context) error                 { return nil }
func (f *fakeModule) Invoke(context.Context, string, []byte) (tool.Result, error) {
	return tool.Result{Success: true}, nil
}

func buildRegistry(t *testing.T, mods ...*fakeModule) *module.Registry {
	t.Helper()
	reg := module.NewRegistry()
	for _, m := range mods {
		copy := m
		if err := reg.Register(func() domainmodule.Module { return copy }); err != nil {
			t.Fatalf("register: %v", err)
		}
		if err := reg.Start(context.Background(), copy.mf.ID); err != nil {
			t.Fatalf("start %s: %v", copy.mf.ID, err)
		}
	}
	return reg
}

type fakeAppMgr struct {
	apps map[string]*appmgr.RuntimeApp
}

func (f *fakeAppMgr) Install(context.Context, string, string) (*appmgr.App, error) { return nil, nil }
func (f *fakeAppMgr) InstallWithOpts(ctx context.Context, source, userJWT string, _ appmgr.InstallOpts) (*appmgr.App, error) {
	return f.Install(ctx, source, userJWT)
}
func (f *fakeAppMgr) Promote(context.Context, string, string) (*appmgr.App, error) {
	return nil, nil
}
func (f *fakeAppMgr) Upgrade(context.Context, string, string, string) (*appmgr.App, error) {
	return nil, nil
}
func (f *fakeAppMgr) Uninstall(context.Context, string, bool) error        { return nil }
func (f *fakeAppMgr) Enable(context.Context, string) error                 { return nil }
func (f *fakeAppMgr) Disable(context.Context, string) error                { return nil }
func (f *fakeAppMgr) SetBYOK(context.Context, string, bool) error          { return nil }
func (f *fakeAppMgr) SetAppPieces(context.Context, string, []string) error { return nil }
func (f *fakeAppMgr) SetDisplayName(context.Context, string, string) error { return nil }
func (f *fakeAppMgr) Reload(context.Context, string) error                 { return nil }
func (f *fakeAppMgr) CheckUpdate(context.Context, string, string) (*appmgr.UpdateInfo, error) {
	return nil, nil
}
func (f *fakeAppMgr) List(context.Context, bool) ([]appmgr.App, error)   { return nil, nil }
func (f *fakeAppMgr) BrokenApps() []appmgr.BrokenApp                     { return nil }
func (f *fakeAppMgr) ReconcileHubApps(context.Context)                   {}
func (f *fakeAppMgr) RefreshVersionCache(context.Context)                {}
func (f *fakeAppMgr) ListDisabled(context.Context) ([]appmgr.App, error) { return nil, nil }
func (f *fakeAppMgr) GetApp(_ context.Context, appID string) (*appmgr.App, error) {
	if app, ok := f.apps[appID]; ok && app != nil && app.Meta != nil {
		return app.Meta, nil
	}
	return nil, appmgr.ErrAppNotFound
}
func (f *fakeAppMgr) Get(_ context.Context, appID string) (*appmgr.RuntimeApp, error) {
	if app, ok := f.apps[appID]; ok {
		return app, nil
	}
	return nil, appmgr.ErrAppNotFound
}
func (f *fakeAppMgr) GetManifest(_ context.Context, appID string) (*schema.AppDefinition, error) {
	if app, ok := f.apps[appID]; ok && app != nil {
		return app.Definition, nil
	}
	return nil, appmgr.ErrAppNotFound
}
func (f *fakeAppMgr) Bootstrap(context.Context) error { return nil }

func appWithModules(appID string, moduleIDs ...string) *appmgr.RuntimeApp {
	mods := make(map[string]schema.ModuleBlock, len(moduleIDs))
	for _, id := range moduleIDs {
		mods[id] = schema.ModuleBlock{}
	}
	return &appmgr.RuntimeApp{
		Meta: &appmgr.App{AppID: appID, Enabled: true},
		Definition: &schema.AppDefinition{
			App:   schema.AppMeta{AppID: appID, Name: appID, Version: "1.0"},
			Tools: &schema.ToolsBlock{Modules: mods},
		},
	}
}

func specsByName(specs []tool.Spec) string {
	names := make([]string, 0, len(specs))
	for _, s := range specs {
		names = append(names, s.Name)
	}
	sort.Strings(names)
	out := ""
	for i, n := range names {
		if i > 0 {
			out += ","
		}
		out += n
	}
	return out
}

func fqnSet(actions []policy.AvailableAction) map[string]bool {
	m := make(map[string]bool, len(actions))
	for _, a := range actions {
		if a.Spec != nil {
			m[a.Spec.Name] = true
		}
	}
	return m
}

func TestRegistryActions_NilRegistry(t *testing.T) {
	a := registryActions{}
	out := a.ForApp("any", "")
	if out != nil {
		t.Errorf("nil registry → got %v, want nil", out)
	}
}

func TestRegistryActions_EmptyRegistry(t *testing.T) {
	a := registryActions{Registry: module.NewRegistry()}
	out := a.ForApp("any", "")
	if len(out) != 0 {
		t.Errorf("empty registry → got %d actions, want 0", len(out))
	}
}

func TestRegistryActions_NoAppMgr_ExposesEverything(t *testing.T) {
	reg := buildRegistry(t,
		newFakeModule("filesystem",
			tool.Spec{Name: "read", RiskLevel: tool.RiskLow},
			tool.Spec{Name: "write", RiskLevel: tool.RiskMedium}),
		newFakeModule("shell",
			tool.Spec{Name: "bash", RiskLevel: tool.RiskHigh}),
	)
	a := registryActions{Registry: reg}
	out := a.ForApp("anything", "")
	fqns := fqnSet(out)
	for _, want := range []string{"filesystem.read", "filesystem.write", "shell.bash"} {
		if !fqns[want] {
			t.Errorf("missing %q in universe %v", want, fqns)
		}
	}
}

func TestRegistryActions_DeclaredSubset_FiltersOthers(t *testing.T) {
	reg := buildRegistry(t,
		newFakeModule("filesystem",
			tool.Spec{Name: "read"},
			tool.Spec{Name: "write"}),
		newFakeModule("shell",
			tool.Spec{Name: "bash"}),
		newFakeModule("http",
			tool.Spec{Name: "get"}),
	)
	apps := &fakeAppMgr{apps: map[string]*appmgr.RuntimeApp{
		"fs-only-app": appWithModules("fs-only-app", "filesystem"),
	}}
	a := registryActions{Registry: reg, Apps: apps}

	got := a.ForApp("fs-only-app", "")
	fqns := fqnSet(got)
	if !fqns["filesystem.read"] || !fqns["filesystem.write"] {
		t.Errorf("filesystem actions missing : %v", fqns)
	}
	if fqns["shell.bash"] || fqns["http.get"] {
		t.Errorf("non-declared modules leaked : %v", fqns)
	}
}

func TestRegistryActions_DeclaredButNotInRegistry_Skipped(t *testing.T) {
	reg := buildRegistry(t,
		newFakeModule("filesystem", tool.Spec{Name: "read"}),
	)
	apps := &fakeAppMgr{apps: map[string]*appmgr.RuntimeApp{
		"missing-app": appWithModules("missing-app", "filesystem", "nonexistent"),
	}}
	a := registryActions{Registry: reg, Apps: apps}

	got := a.ForApp("missing-app", "")
	fqns := fqnSet(got)
	if !fqns["filesystem.read"] {
		t.Errorf("declared+loaded module missing : %v", fqns)
	}
	if len(got) != 1 {
		t.Errorf("expected 1 action (only filesystem.read), got %d : %v", len(got), fqns)
	}
}

func TestRegistryActions_AppDeclaresEmpty_GetsNothing(t *testing.T) {
	reg := buildRegistry(t,
		newFakeModule("filesystem", tool.Spec{Name: "read"}),
		newFakeModule("shell", tool.Spec{Name: "bash"}),
	)
	cases := map[string]*appmgr.RuntimeApp{
		"nil-tools-block": {
			Meta: &appmgr.App{AppID: "nil-tools-block", Enabled: true},
			Definition: &schema.AppDefinition{
				App:   schema.AppMeta{AppID: "nil-tools-block"},
				Tools: nil,
			},
		},
		"nil-modules-map": {
			Meta: &appmgr.App{AppID: "nil-modules-map", Enabled: true},
			Definition: &schema.AppDefinition{
				App:   schema.AppMeta{AppID: "nil-modules-map"},
				Tools: &schema.ToolsBlock{Modules: nil},
			},
		},
	}
	for name, app := range cases {
		t.Run(name, func(t *testing.T) {
			apps := &fakeAppMgr{apps: map[string]*appmgr.RuntimeApp{name: app}}
			a := registryActions{Registry: reg, Apps: apps}
			got := a.ForApp(name, "")
			if len(got) != 0 {
				t.Errorf("resolved app with no declared modules must get ZERO actions, got %d : %v", len(got), fqnSet(got))
			}
		})
	}
}

func TestRegistryActions_AppNotFound_FallsBackToUniverse(t *testing.T) {
	reg := buildRegistry(t,
		newFakeModule("filesystem", tool.Spec{Name: "read"}),
	)
	apps := &fakeAppMgr{apps: nil}
	a := registryActions{Registry: reg, Apps: apps}

	got := a.ForApp("never-installed", "")
	if len(got) != 1 {
		t.Errorf("missing app → expected fallback universe, got %d", len(got))
	}
}

func TestRegistryActions_SpecNameIsFQN(t *testing.T) {
	reg := buildRegistry(t,
		newFakeModule("filesystem",
			tool.Spec{Name: "read", Description: "read a file"}),
	)
	a := registryActions{Registry: reg}
	got := a.ForApp("any", "")
	if len(got) != 1 {
		t.Fatalf("expected 1 action, got %d", len(got))
	}
	if got[0].Spec.Name != "filesystem.read" {
		t.Errorf("spec.Name = %q, want filesystem.read (FQN form)", got[0].Spec.Name)
	}
	if got[0].Module != "filesystem" || got[0].Action != "read" {
		t.Errorf("action shape wrong : module=%q action=%q", got[0].Module, got[0].Action)
	}
}

func TestRegistryActions_DoesNotMutateManifest(t *testing.T) {
	mod := newFakeModule("filesystem",
		tool.Spec{Name: "read", Description: "read a file"})
	reg := buildRegistry(t, mod)
	a := registryActions{Registry: reg}
	_ = a.ForApp("any", "")
	mfSpecs := mod.Manifest().Tools
	if specsByName(mfSpecs) != "read" {
		t.Errorf("manifest tools were mutated : %s", specsByName(mfSpecs))
	}
}

func TestRegistryActions_PreservesRiskAndIrreversibility(t *testing.T) {
	reg := buildRegistry(t,
		newFakeModule("danger",
			tool.Spec{
				Name:         "wipe",
				RiskLevel:    tool.RiskHigh,
				Irreversible: true,
				Tags:         []string{"destructive"},
			}),
	)
	a := registryActions{Registry: reg}
	got := a.ForApp("any", "")
	if got[0].Spec.RiskLevel != tool.RiskHigh {
		t.Errorf("risk lost : %q", got[0].Spec.RiskLevel)
	}
	if !got[0].Spec.Irreversible {
		t.Errorf("irreversible lost")
	}
	if len(got[0].Spec.Tags) != 1 || got[0].Spec.Tags[0] != "destructive" {
		t.Errorf("tags lost : %v", got[0].Spec.Tags)
	}
}

func TestRegistryActions_Concurrent(t *testing.T) {
	reg := buildRegistry(t,
		newFakeModule("filesystem",
			tool.Spec{Name: "read"}, tool.Spec{Name: "write"}),
	)
	a := registryActions{Registry: reg}

	const N = 200
	var wg sync.WaitGroup
	wg.Add(N)
	for i := 0; i < N; i++ {
		go func() {
			defer wg.Done()
			got := a.ForApp("any", "")
			if len(got) != 2 {
				t.Errorf("concurrent got %d actions, want 2", len(got))
			}
		}()
	}
	wg.Wait()
}
