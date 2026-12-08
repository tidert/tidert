package schema

import "encoding/json"

type HookEvent string

const (
	HookEventTurnStart       HookEvent = "turn_start"
	HookEventTurnEnd         HookEvent = "turn_end"
	HookEventStop            HookEvent = "stop"
	HookEventToolStart       HookEvent = "tool_start"
	HookEventToolEnd         HookEvent = "tool_end"
	HookEventPreToolUse      HookEvent = "pre_tool_use"
	HookEventPostToolUse     HookEvent = "post_tool_use"
	HookEventPreFinish       HookEvent = "pre_finish"
	HookEventUserPrompt      HookEvent = "user_prompt"
	HookEventSessionStart    HookEvent = "session_start"
	HookEventSessionEnd      HookEvent = "session_end"
	HookEventPreCompact      HookEvent = "pre_compact"
	HookEventError           HookEvent = "error"
	HookEventApprovalRequest HookEvent = "approval_request"
	HookEventAgentSpawn      HookEvent = "agent_spawn"
	HookEventAgentComplete   HookEvent = "agent_complete"
	HookEventActivation      HookEvent = "activation"
)

var AllHookEvents = []HookEvent{
	HookEventTurnStart, HookEventTurnEnd, HookEventStop,
	HookEventToolStart, HookEventToolEnd,
	HookEventPreToolUse, HookEventPostToolUse, HookEventPreFinish,
	HookEventUserPrompt,
	HookEventSessionStart, HookEventSessionEnd,
	HookEventPreCompact, HookEventError,
	HookEventApprovalRequest,
	HookEventAgentSpawn, HookEventAgentComplete,
	HookEventActivation,
}

var NotYetRoutedHookEvents = map[HookEvent]string{
	HookEventAgentSpawn:    "multi-agent is not implemented in this build",
	HookEventAgentComplete: "multi-agent is not implemented in this build",
	HookEventActivation:    "activation is declared-only and not routed at the hook layer",
}

type HookConditionType string

const (
	CondAlways          HookConditionType = "always"
	CondNever           HookConditionType = "never"
	CondContextPressure HookConditionType = "context_pressure"
	CondTurnCount       HookConditionType = "turn_count"
	CondToolCalls       HookConditionType = "tool_calls"
	CondMessageCount    HookConditionType = "message_count"
	CondToolName        HookConditionType = "tool_name"
	CondToolFailed      HookConditionType = "tool_failed"
	CondContentContains HookConditionType = "content_contains"
	CondErrorType       HookConditionType = "error_type"
	CondExpression      HookConditionType = "expression"
	CondAllOf           HookConditionType = "all_of"
	CondAnyOf           HookConditionType = "any_of"
	CondNot             HookConditionType = "not"
)

var AllHookConditions = []HookConditionType{
	CondAlways, CondNever,
	CondContextPressure, CondTurnCount, CondToolCalls, CondMessageCount,
	CondToolName, CondToolFailed,
	CondContentContains, CondErrorType, CondExpression,
	CondAllOf, CondAnyOf, CondNot,
}

type HookActionType string

const (
	ActionCompactContext     HookActionType = "compact_context"
	ActionInjectMessage      HookActionType = "inject_message"
	ActionModuleAction       HookActionType = "module_action"
	ActionModuleActionInject HookActionType = "module_action_inject"
	ActionLog                HookActionType = "log"
	ActionShell              HookActionType = "shell"
	ActionGate               HookActionType = "gate"
	ActionTransformParams    HookActionType = "transform_params"
	ActionTransformResult    HookActionType = "transform_result"
	ActionChain              HookActionType = "chain"
	ActionNotify             HookActionType = "notify"
	ActionPipe               HookActionType = "pipe"
	ActionLSPDiagnose        HookActionType = "lsp_diagnose"
	ActionCompileYAML        HookActionType = "compile_yaml"
	ActionAutoTestDeploy     HookActionType = "auto_test_deploy"

	ActionNoop HookActionType = "noop"
)

var AllHookActions = []HookActionType{
	ActionCompactContext, ActionInjectMessage,
	ActionModuleAction, ActionModuleActionInject,
	ActionLog, ActionShell, ActionGate,
	ActionTransformParams, ActionTransformResult,
	ActionChain, ActionNotify, ActionPipe, ActionLSPDiagnose,
	ActionCompileYAML, ActionAutoTestDeploy,
}

type Hook struct {
	ID        string        `yaml:"id" json:"id"`
	On        HookEvent     `yaml:"on,omitempty" json:"on,omitempty"`
	Event     HookEvent     `yaml:"event,omitempty" json:"event,omitempty"`
	OnTrue    HookEvent     `yaml:"true,omitempty" json:"true,omitempty"`
	Condition HookCondition `yaml:"condition" json:"condition"`
	Action    HookAction    `yaml:"action" json:"action"`
	Cooldown  float64       `yaml:"cooldown,omitempty" json:"cooldown,omitempty"`
	MaxFires  int           `yaml:"max_fires,omitempty" json:"max_fires,omitempty"`
	Priority  int           `yaml:"priority,omitempty" json:"priority,omitempty"`
	Enabled   *bool         `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	Timeout   float64       `yaml:"timeout,omitempty" json:"timeout,omitempty"`
	Tags      []string      `yaml:"tags,omitempty" json:"tags,omitempty"`
}

type HookCondition struct {
	Type   HookConditionType `yaml:"type" json:"type"`
	Params map[string]any    `yaml:",inline" json:"-"`
}

// MarshalJSON/UnmarshalJSON inline Params into the same object as Type,
// mirroring the yaml:",inline" tag above. Without this, `json:"-"` on Params
// means the .frc compiled-artifact cache (internal/application/compiler/codegen, which
// round-trips AppDefinition through json.Marshal/Unmarshal) silently drops
// every condition's parameters - a hook compiles and validates fine (that
// path reads the freshly-parsed YAML struct directly) but at real runtime,
// once the app is loaded from its cached .frc, every condition with
// parameters (all of them except always/never/tool_failed) evaluates against
// an empty Params map. Confirmed live: a real turn on a real installed app
// showed a hook firing with a required action param reported missing, even
// though the exact same YAML compiled and validated without error.
func (c HookCondition) MarshalJSON() ([]byte, error) {
	out := make(map[string]any, len(c.Params)+1)
	for k, v := range c.Params {
		out[k] = v
	}
	out["type"] = string(c.Type)
	return json.Marshal(out)
}

func (c *HookCondition) UnmarshalJSON(data []byte) error {
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if t, ok := raw["type"].(string); ok {
		c.Type = HookConditionType(t)
	}
	delete(raw, "type")
	c.Params = raw
	return nil
}

type HookAction struct {
	Type   HookActionType `yaml:"type" json:"type"`
	Params map[string]any `yaml:",inline" json:"-"`
}

// See HookCondition.MarshalJSON/UnmarshalJSON above - same bug, same fix.
func (a HookAction) MarshalJSON() ([]byte, error) {
	out := make(map[string]any, len(a.Params)+1)
	for k, v := range a.Params {
		out[k] = v
	}
	out["type"] = string(a.Type)
	return json.Marshal(out)
}

func (a *HookAction) UnmarshalJSON(data []byte) error {
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if t, ok := raw["type"].(string); ok {
		a.Type = HookActionType(t)
	}
	delete(raw, "type")
	a.Params = raw
	return nil
}
