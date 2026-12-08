package compiler_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/catalog"
	"github.com/fluxrt/fluxrt/runtime/pkg/module"

	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/bash"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/browser"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/filesystem"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/http"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/lsp"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/mcp"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/scheduler"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/web"
)

func TestDumpModuleConfigSchemas(t *testing.T) {
	out := os.Getenv("MODULE_CONFIG_OUT")
	if out == "" {
		t.Skip("set MODULE_CONFIG_OUT to write the module config schemas")
	}
	sources := []catalog.ManifestSource{catalog.RegistrySource{Registry: module.Default}}
	if mani := repoManifestsDir(t); mani != "" {
		sources = append(sources, catalog.DirSource{Dir: mani})
	}
	cat, err := catalog.New(sources...)
	if err != nil {
		t.Fatal(err)
	}
	index := map[string]any{}
	for _, id := range cat.ModuleIDs() {
		if schema, ok := cat.ConfigSchema(id); ok {
			index[id] = schema
		}
	}
	data, err := json.MarshalIndent(index, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Clean(out), data, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d module config schemas written", len(index))
}
