package compiler_test

import (
	"encoding/json"
	"os"
	"sort"
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/compiler/catalog"
	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
)

type hookParamOut struct {
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	Required bool     `json:"required,omitempty"`
	Enum     []string `json:"enum,omitempty"`
}

type hookSpecOut struct {
	Name   string         `json:"name"`
	Params []hookParamOut `json:"params,omitempty"`
}

type hookSpecsOut struct {
	Events     []string      `json:"events"`
	NotRouted  []string      `json:"not_routed"`
	Conditions []hookSpecOut `json:"conditions"`
	Actions    []hookSpecOut `json:"actions"`
}

func TestDumpHookSpecs(t *testing.T) {
	out := os.Getenv("HOOK_SPECS_OUT")
	if out == "" {
		t.Skip("set HOOK_SPECS_OUT to write the hook specs")
	}
	params := func(in []catalog.HookParamSpec) []hookParamOut {
		res := make([]hookParamOut, 0, len(in))
		for _, p := range in {
			res = append(res, hookParamOut{Name: p.Name, Type: p.Type, Required: p.Required, Enum: p.Enum})
		}
		return res
	}
	doc := hookSpecsOut{}
	for _, e := range schema.AllHookEvents {
		doc.Events = append(doc.Events, string(e))
	}
	for e := range schema.NotYetRoutedHookEvents {
		doc.NotRouted = append(doc.NotRouted, string(e))
	}
	sort.Strings(doc.NotRouted)
	for _, c := range catalog.HookConditions {
		doc.Conditions = append(doc.Conditions, hookSpecOut{Name: c.Name, Params: params(c.Params)})
	}
	for _, a := range catalog.HookActions {
		doc.Actions = append(doc.Actions, hookSpecOut{Name: a.Name, Params: params(a.Params)})
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, data, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d events, %d conditions, %d actions", len(doc.Events), len(doc.Conditions), len(doc.Actions))
}
