package server

import (
	"context"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	domainmodule "github.com/fluxrt/fluxrt/runtime/internal/domain/module"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/database"
	"github.com/fluxrt/fluxrt/runtime/pkg/module"
)

// TestDatabasePromptSection_RealDispatchPath proves the database module's
// awareness of its own connections reaches the agent through the exact same
// production code path bootstrap.go wires up - registryContributors.Gather -
// not just a direct call to the module's own method.
func TestDatabasePromptSection_RealDispatchPath(t *testing.T) {
	appID := "app-real-dispatch"
	apps := &fakeAppMgr{apps: map[string]*appmgr.RuntimeApp{
		appID: {
			Meta: &appmgr.App{AppID: appID, Enabled: true},
			Definition: &schema.AppDefinition{
				App: schema.AppMeta{AppID: appID, Name: appID, Version: "1.0"},
				Tools: &schema.ToolsBlock{Modules: map[string]schema.ModuleBlock{
					"database": {Config: map[string]any{
						"databases": []map[string]any{{
							"name": "analytics_db",
							"kind": "postgres",
							"dsn":  "postgres://x",
							"security": map[string]any{
								"mode":           "read_only",
								"allowed_tables": []string{"events"},
							},
						}},
					}},
				}},
			},
		},
	}}
	database.Setup(apps)
	defer database.Setup(nil)

	reg := module.NewRegistry()
	if err := reg.Register(func() domainmodule.Module { return database.New() }); err != nil {
		t.Fatalf("register database module: %v", err)
	}
	if err := reg.Start(context.Background(), "database"); err != nil {
		t.Fatalf("start database module: %v", err)
	}

	c := registryContributors{Registry: reg}
	sections, _ := c.Gather(domainmodule.PromptScope{AppID: appID}, []string{"database"})
	if len(sections) != 1 {
		t.Fatalf("expected 1 prompt section from the real dispatch path, got %d: %+v", len(sections), sections)
	}
	content := sections[0].Content
	for _, want := range []string{"analytics_db", "postgres", "events", "read-only"} {
		if !strings.Contains(content, want) {
			t.Errorf("real-dispatch prompt section missing %q, got:\n%s", want, content)
		}
	}
}
