package compiler_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/fluxrt/fluxrt/internal/compiler/catalog"
	"github.com/fluxrt/fluxrt/pkg/module"

	_ "github.com/fluxrt/fluxrt/internal/modules/bash"
	_ "github.com/fluxrt/fluxrt/internal/modules/browser"
	_ "github.com/fluxrt/fluxrt/internal/modules/filesystem"
	_ "github.com/fluxrt/fluxrt/internal/modules/http"
	_ "github.com/fluxrt/fluxrt/internal/modules/lsp"
	_ "github.com/fluxrt/fluxrt/internal/modules/mcp"
	_ "github.com/fluxrt/fluxrt/internal/modules/scheduler"
	_ "github.com/fluxrt/fluxrt/internal/modules/web"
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
