package schema

import (
	"encoding/json"
	"testing"
)

// The .frc compiled-artifact cache round-trips the whole AppDefinition
// through encoding/json (see internal/application/compiler/codegen.Encode/Decode).
// HookCondition.Params and HookAction.Params carry json:"-" (mirroring
// yaml:",inline") so json.Marshal on the plain struct silently drops every
// condition/action parameter - a hook with `condition: {type: tool_name,
// name: "web.search"}` decodes back as just `{type: tool_name}`. Compile-time
// validation never catches this because it reads the freshly YAML-parsed
// struct directly, never the .frc round-trip. Live-confirmed on
// hook-stress-h20: install → real turn → "module_action: 'action' required"
// even though the installed app.yaml clearly had action: web.search.
func TestHookCondition_JSONRoundTrip_PreservesParams(t *testing.T) {
	c := HookCondition{
		Type: CondToolName,
		Params: map[string]any{
			"name": "web.search",
		},
	}
	data, err := json.Marshal(c)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var got HookCondition
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if got.Type != CondToolName {
		t.Errorf("Type = %q, want %q", got.Type, CondToolName)
	}
	if got.Params["name"] != "web.search" {
		t.Errorf("Params[name] = %v, want %q (param dropped by round-trip)", got.Params["name"], "web.search")
	}
}

func TestHookAction_JSONRoundTrip_PreservesParams(t *testing.T) {
	a := HookAction{
		Type: ActionModuleAction,
		Params: map[string]any{
			"action": "web.search",
			"params": map[string]any{"query": "fluxrt status"},
		},
	}
	data, err := json.Marshal(a)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var got HookAction
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if got.Type != ActionModuleAction {
		t.Errorf("Type = %q, want %q", got.Type, ActionModuleAction)
	}
	if got.Params["action"] != "web.search" {
		t.Errorf("Params[action] = %v, want %q (param dropped by round-trip)", got.Params["action"], "web.search")
	}
}

func TestHook_JSONRoundTrip_FullShape(t *testing.T) {
	h := Hook{
		ID: "h20-bare-action-name",
		On: HookEventTurnEnd,
		Condition: HookCondition{
			Type: CondAlways,
		},
		Action: HookAction{
			Type: ActionModuleAction,
			Params: map[string]any{
				"action": "web.search",
				"params": map[string]any{"query": "fluxrt status"},
			},
		},
	}
	data, err := json.Marshal(h)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var got Hook
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if got.ID != h.ID {
		t.Errorf("ID = %q, want %q", got.ID, h.ID)
	}
	if got.Action.Params["action"] != "web.search" {
		t.Errorf("Action.Params[action] = %v, want %q", got.Action.Params["action"], "web.search")
	}
}
