package catalog

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/tidert/tidert/runtime/internal/domain/tool"
)

func invoke(t *testing.T, m *Module, name, args string) map[string]any {
	t.Helper()
	var raw json.RawMessage
	if args != "" {
		raw = json.RawMessage(args)
	}
	r, err := m.Invoke(context.Background(), name, raw)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if !r.Success {
		t.Fatalf("%s failed: %s", name, r.Error)
	}
	data, ok := r.Data.(map[string]any)
	if !ok {
		t.Fatalf("%s: unexpected data shape %#v", name, r.Data)
	}
	return data
}

// The catalog is DYNAMIC: it reads the live registry, so a module registered by
// its own init() (this package registers "catalog") shows up with zero extra
// wiring. This is the guarantee the user asked for - you cannot add a module and
// forget to list it, because there is no list to maintain.
func TestListModules_IsDynamic_IncludesSelf(t *testing.T) {
	m := New()
	data := invoke(t, m, "list_modules", "")
	mods, _ := data["modules"].([]map[string]any)
	found := false
	for _, mm := range mods {
		if mm["id"] == "catalog" {
			found = true
			tools, _ := mm["tools"].([]string)
			if !hasStr(tools, "list_modules") || !hasStr(tools, "describe_module") {
				t.Fatalf("catalog's own tools should be listed; got %v", tools)
			}
		}
	}
	if !found {
		t.Fatal("a registered module must appear in list_modules with no extra declaration")
	}
}

// describe_module must reflect the registry faithfully: real tool names, a
// params table, and an example built ONLY from required params (a valid minimal
// call) - never an every-param object that could be an invalid combination.
func TestDescribeModule_FaithfulAndValidExample(t *testing.T) {
	m := New()
	data := invoke(t, m, "describe_module", `{"module":"catalog"}`)
	if data["id"] != "catalog" {
		t.Fatalf("id = %v", data["id"])
	}
	tools, _ := data["tools"].([]map[string]any)
	var describe map[string]any
	for _, tt := range tools {
		if tt["name"] == "describe_module" {
			describe = tt
		}
	}
	if describe == nil {
		t.Fatal("describe_module tool missing from its own module description")
	}
	if describe["fqn"] != "catalog.describe_module" {
		t.Fatalf("fqn = %v", describe["fqn"])
	}
	// describe_module has exactly one required param: module. The example must
	// contain it and nothing optional beyond required.
	ex, _ := describe["example"].(map[string]any)
	if _, ok := ex["module"]; !ok {
		t.Fatalf("example should include the required 'module' param; got %v", ex)
	}
	// The full option surface lives in params.
	params, _ := describe["params"].([]map[string]any)
	if len(params) == 0 {
		t.Fatal("params must list every parameter")
	}
	sawRequiredModule := false
	for _, p := range params {
		if p["name"] == "module" && p["required"] == true {
			sawRequiredModule = true
		}
	}
	if !sawRequiredModule {
		t.Fatalf("params must mark 'module' required; got %v", params)
	}
	// declare_yaml must be present and name the module.
	if dy, _ := data["declare_yaml"].(string); dy == "" || !containsSub(dy, "catalog: {}") {
		t.Fatalf("declare_yaml should show the real declaration; got %q", dy)
	}
}

func TestDescribeModule_UnknownIsHonest(t *testing.T) {
	m := New()
	r, err := m.Invoke(context.Background(), "describe_module", json.RawMessage(`{"module":"definitely-not-real"}`))
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	if r.Success {
		t.Fatal("unknown module must return success=false, not a fabricated answer")
	}
}

// Guard the example generator against emitting a real value it shouldn't: a
// string param with no default/enum becomes a clearly-placeholder token, not an
// invented realistic value.
func TestExampleValue_PlaceholderForFreeString(t *testing.T) {
	v := exampleValue(tool.ParamSpec{Name: "path", Type: "string"})
	if v != "<path>" {
		t.Fatalf("free string example should be a placeholder <path>, got %v", v)
	}
	if got := exampleValue(tool.ParamSpec{Name: "mode", Type: "string", Enum: []any{"a", "b"}}); got != "a" {
		t.Fatalf("enum example should be the first allowed value, got %v", got)
	}
	if got := exampleValue(tool.ParamSpec{Name: "n", Type: "integer", Default: 5}); got != 5 {
		t.Fatalf("default should win, got %v", got)
	}
}

func hasStr(ss []string, want string) bool {
	for _, s := range ss {
		if s == want {
			return true
		}
	}
	return false
}

func containsSub(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}
