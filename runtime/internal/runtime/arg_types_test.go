package runtime

import (
	"reflect"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

func TestMatchArgumentTypes_OnlyExactConversions(t *testing.T) {
	typed := func(v any) map[string]any { return map[string]any{"type": v} }
	offered := []llm.ToolSpec{{Name: "update_settings", Canonical: "mcp_host.update_settings", Parameters: map[string]any{
		"type": "object",
		"properties": map[string]any{
			"rate": typed("number"), "maybe": typed([]any{"number", "null"}), "count": typed("integer"), "on": typed("boolean"),
			"name": typed("string"), "either": typed([]any{"string", "number"}), "untyped": map[string]any{},
		},
	}}}
	for _, c := range []struct {
		key       string
		got, want any
	}{
		{"rate", "20", 20.0}, {"rate", "-1.5", -1.5}, {"rate", 20.0, 20.0},
		{"rate", "20%", "20%"}, {"rate", "", ""}, {"rate", "NaN", "NaN"}, {"rate", "Inf", "Inf"}, {"rate", "0x10", "0x10"},
		{"rate", "1_000", "1_000"}, {"rate", "1,5", "1,5"}, {"rate", "007", "007"}, {"rate", "99999999999999999999", "99999999999999999999"},
		{"maybe", "20", 20.0}, {"count", "3", 3.0}, {"count", "3.5", "3.5"},
		{"on", "true", true}, {"on", "false", false}, {"on", "yes", "yes"}, {"on", "1", "1"},
		{"name", "20", "20"}, {"either", "20", "20"}, {"untyped", "20", "20"}, {"unknown", "20", "20"},
	} {
		for _, name := range []string{"update_settings", "mcp_host.update_settings"} {
			calls := []llm.ChatToolCall{{Name: name, Arguments: map[string]any{c.key: c.got}}}
			canonicalizeToolCallNames(calls, offered)
			matchArgumentTypes(calls, offered, nil)
			if got := calls[0].Arguments[c.key]; !reflect.DeepEqual(got, c.want) {
				t.Errorf("%s %s=%#v became %#v, want %#v", name, c.key, c.got, got, c.want)
			}
		}
	}
	other := []llm.ChatToolCall{{Name: "other", Arguments: map[string]any{"rate": "20"}}}
	matchArgumentTypes(other, offered, nil)
	if other[0].Arguments["rate"] != "20" {
		t.Error("a tool that was not offered is left alone")
	}
}

func TestMatchArgumentTypes_AToolRunThroughExecuteToo(t *testing.T) {
	reachable := []llm.ToolSpec{{Name: "renew", Canonical: "mcp_library.renew", Parameters: map[string]any{
		"properties": map[string]any{"days": map[string]any{"type": "integer"}, "note": map[string]any{"type": "string"}},
	}}}
	for _, name := range []string{"renew", "mcp_library.renew"} {
		params := map[string]any{"days": "14", "note": "7"}
		calls := []llm.ChatToolCall{{Name: "context_builder__execute_tool", Arguments: map[string]any{"name": name, "params": params}}}
		matchArgumentTypes(calls, nil, reachable)
		if params["days"] != 14.0 || params["note"] != "7" || calls[0].Arguments["name"] != name {
			t.Errorf("%s: %v", name, calls[0].Arguments)
		}
	}
}

func TestMatchArgumentTypes_ObjectsAndListsSentAsJSONText(t *testing.T) {
	typed := func(v any) map[string]any { return map[string]any{"type": v} }
	offered := []llm.ToolSpec{{Name: "create_events", Canonical: "mcp_host.create_events", Parameters: map[string]any{
		"properties": map[string]any{"events": typed("array"), "criteria": typed("object"), "maybe": typed([]any{"object", "null"}), "note": typed("string")},
	}}}
	for _, c := range []struct {
		key       string
		got, want any
	}{
		{"events", `[{"date":"2026-12-04","type":"flight"}]`, []any{map[string]any{"date": "2026-12-04", "type": "flight"}}},
		{"events", ` [1, 2] `, []any{1.0, 2.0}},
		{"criteria", `{"continents":["Europe"]}`, map[string]any{"continents": []any{"Europe"}}},
		{"maybe", `{"a":1}`, map[string]any{"a": 1.0}},
		{"events", `{"date":"x"}`, `{"date":"x"}`},
		{"criteria", `[1]`, `[1]`},
		{"events", `[1,`, `[1,`},
		{"criteria", "Europe", "Europe"},
		{"note", `{"a":1}`, `{"a":1}`},
	} {
		calls := []llm.ChatToolCall{{Name: "create_events", Arguments: map[string]any{c.key: c.got}}}
		matchArgumentTypes(calls, offered, nil)
		if got := calls[0].Arguments[c.key]; !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s=%#v became %#v, want %#v", c.key, c.got, got, c.want)
		}
	}

	params := `{"events": "[{\"date\":\"2026-12-04\"}]"}`
	calls := []llm.ChatToolCall{{Name: "context_builder__execute_tool", Arguments: map[string]any{"name": "create_events", "params": params}}}
	matchArgumentTypes(calls, nil, offered)
	inner, _ := calls[0].Arguments["params"].(map[string]any)
	if !reflect.DeepEqual(inner["events"], []any{map[string]any{"date": "2026-12-04"}}) {
		t.Errorf("params sent as JSON text through execute_tool: %#v", calls[0].Arguments["params"])
	}
}

func TestMatchArgumentTypes_TypeOrNullWrittenAsAnyOf(t *testing.T) {
	branch := func(types ...string) []any {
		var out []any
		for _, ty := range types {
			out = append(out, map[string]any{"type": ty})
		}
		return out
	}
	offered := []llm.ToolSpec{{Name: "set_reminder", Parameters: map[string]any{
		"type": "object",
		"properties": map[string]any{
			"days":   map[string]any{"anyOf": branch("integer", "null")},
			"paused": map[string]any{"oneOf": branch("boolean", "null")},
			"either": map[string]any{"anyOf": branch("string", "number")},
		},
	}}}
	for _, c := range []struct {
		key       string
		got, want any
	}{
		{"days", "14", 14.0}, {"days", "14 days", "14 days"}, {"paused", "true", true}, {"either", "20", "20"},
	} {
		calls := []llm.ChatToolCall{{Name: "set_reminder", Arguments: map[string]any{c.key: c.got}}}
		matchArgumentTypes(calls, offered, nil)
		if got := calls[0].Arguments[c.key]; !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s=%#v became %#v, want %#v", c.key, c.got, got, c.want)
		}
	}
}
