package validate

import (
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/diagnostic"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
)

func runMounts(mounts []any) *diagnostic.Bag {
	bag := diagnostic.NewBag()
	def := &schema.AppDefinition{
		Tools: &schema.ToolsBlock{
			Modules: map[string]schema.ModuleBlock{
				"filesystem": {Config: map[string]any{"mounts": mounts}},
			},
		},
	}
	CheckFilesystemMounts("app.yaml", def, bag)
	return bag
}

func TestCheckFilesystemMountsValid(t *testing.T) {
	bag := runMounts([]any{
		map[string]any{"name": "knowledge", "path": "knowledge"},
		map[string]any{"name": "docs", "path": "app:fluxrt-docs/docs"},
	})
	if n := len(bag.Errors()); n != 0 {
		t.Fatalf("valid mounts produced %d errors: %v", n, bag.Errors())
	}
}

func TestCheckFilesystemMountsErrors(t *testing.T) {
	cases := []struct {
		name   string
		mounts []any
	}{
		{"missing name", []any{map[string]any{"path": "knowledge"}}},
		{"missing path", []any{map[string]any{"name": "knowledge"}}},
		{"duplicate name", []any{
			map[string]any{"name": "a", "path": "one"},
			map[string]any{"name": "a", "path": "two"},
		}},
		{"escapes via ..", []any{map[string]any{"name": "a", "path": "../escape"}}},
		{"absolute path", []any{map[string]any{"name": "a", "path": "/etc"}}},
		{"whole install dir", []any{map[string]any{"name": "a", "path": "."}}},
		{"reserved .fluxrt", []any{map[string]any{"name": "a", "path": ".fluxrt"}}},
		{"reserved app.yaml", []any{map[string]any{"name": "a", "path": "app.yaml"}}},
		{"reserved app.frc", []any{map[string]any{"name": "a", "path": "app.frc"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := runMounts(c.mounts)
			if n := len(bag.Errors()); n == 0 {
				t.Fatalf("expected an error, got none")
			}
		})
	}
}

func TestCheckFilesystemMountsNoop(t *testing.T) {
	bag := diagnostic.NewBag()
	def := &schema.AppDefinition{Tools: &schema.ToolsBlock{}}
	CheckFilesystemMounts("app.yaml", def, bag)
	if n := len(bag.Errors()); n != 0 {
		t.Fatalf("no filesystem module declared: expected 0 errors, got %d", n)
	}

	bag2 := diagnostic.NewBag()
	def2 := &schema.AppDefinition{}
	CheckFilesystemMounts("app.yaml", def2, bag2)
	if n := len(bag2.Errors()); n != 0 {
		t.Fatalf("nil Tools block: expected 0 errors, got %d", n)
	}
}
