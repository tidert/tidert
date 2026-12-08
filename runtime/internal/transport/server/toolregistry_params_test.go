package server

import (
	"testing"

	"github.com/fluxrt/fluxrt/runtime/pkg/module"
)

func TestRegistryCarriesToolParams(t *testing.T) {
	acts := registryActions{Registry: module.Default}.AllRegistry()
	if len(acts) == 0 {
		t.Fatal("no actions from the default registry")
	}

	var withParams, total int
	var readParams []toolCatalogParam
	for _, a := range acts {
		if a.Spec == nil {
			continue
		}
		total++
		params := toolCatalogParams(a.Spec.Params)
		if len(params) > 0 {
			withParams++
		}
		if a.Module == "filesystem" && a.Action == "read" {
			readParams = params
		}
	}

	if withParams == 0 {
		t.Fatalf("no tool exposes its parameters: the builder would have nothing to draw (%d specs)", total)
	}
	if len(readParams) == 0 {
		t.Fatal("filesystem.read takes a path: its parameters must reach the client")
	}

	var path *toolCatalogParam
	for i := range readParams {
		if readParams[i].Name == "path" {
			path = &readParams[i]
		}
	}
	if path == nil {
		t.Fatalf("filesystem.read must expose path, got %v", readParams)
	}
	if path.Type != "string" {
		t.Fatalf("path is a string, got %q", path.Type)
	}
	if path.Description == "" {
		t.Fatal("a parameter without its description leaves the author guessing")
	}

	var required, enums, nested int
	for _, a := range acts {
		if a.Spec == nil {
			continue
		}
		for _, p := range toolCatalogParams(a.Spec.Params) {
			if p.Required {
				required++
			}
			if len(p.Enum) > 0 {
				enums++
			}
			if p.Items != nil || len(p.Properties) > 0 {
				nested++
			}
		}
	}
	if required == 0 {
		t.Fatal("no parameter comes out required: the flag is lost in serialization")
	}
	if nested == 0 {
		t.Fatal("no parameter comes out with items or properties: lists and objects would lose their shape")
	}
	t.Logf("%d specs, %d with parameters, %d required, %d enums, %d nested", total, withParams, required, enums, nested)
}
