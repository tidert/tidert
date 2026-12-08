package runtime

import (
	"encoding/json"
	"math"
	"regexp"

	"github.com/fluxrt/fluxrt/runtime/internal/application/toolname"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

const maxExactInteger = 1 << 53

var jsonNumber = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][-+]?[0-9]+)?$`)

func matchArgumentTypes(calls []llm.ChatToolCall, offered, reachable []llm.ToolSpec) {
	for i := range calls {
		matchThroughExecute(&calls[i], reachable)
		for key, value := range calls[i].Arguments {
			text, ok := value.(string)
			if !ok {
				continue
			}
			if typed, ok := exactly(text, declaredType(calls[i].Name, key, offered)); ok {
				calls[i].Arguments[key] = typed
			}
		}
	}
}

func matchThroughExecute(call *llm.ChatToolCall, reachable []llm.ToolSpec) {
	if len(reachable) == 0 || toolname.Canonicalize(call.Name) != "context_builder.execute_tool" {
		return
	}
	name, _ := call.Arguments["name"].(string)
	if text, ok := call.Arguments["params"].(string); ok {
		if parsed, ok := exactly(text, "object"); ok {
			call.Arguments["params"] = parsed
		}
	}
	params, _ := call.Arguments["params"].(map[string]any)
	if name == "" || params == nil {
		return
	}
	inner := []llm.ChatToolCall{{Name: name, Arguments: params}}
	canonicalizeToolCallNames(inner, reachable)
	matchArgumentTypes(inner, reachable, nil)
}

func declaredType(name, key string, offered []llm.ToolSpec) string {
	for _, t := range offered {
		canonical := t.Canonical
		if canonical == "" {
			canonical = toolname.Canonicalize(t.Name)
		}
		if name != t.Name && name != canonical {
			continue
		}
		props, _ := t.Parameters["properties"].(map[string]any)
		param, _ := props[key].(map[string]any)
		return typeOf(param)
	}
	return ""
}

func typeOf(param map[string]any) string {
	var types []any
	switch declared := param["type"].(type) {
	case string:
		return declared
	case []any:
		types = declared
	}
	for _, union := range []string{"anyOf", "oneOf"} {
		branches, _ := param[union].([]any)
		for _, b := range branches {
			branch, _ := b.(map[string]any)
			if ty, ok := branch["type"].(string); ok {
				types = append(types, ty)
			}
		}
	}
	only := ""
	for _, d := range types {
		if s, _ := d.(string); s != "null" {
			if only != "" && only != s {
				return ""
			}
			only = s
		}
	}
	return only
}

func exactly(text, declared string) (any, bool) {
	switch declared {
	case "boolean":
		return text == "true", text == "true" || text == "false"
	case "number", "integer":
		var n float64
		if !jsonNumber.MatchString(text) || json.Unmarshal([]byte(text), &n) != nil || math.Abs(n) > maxExactInteger {
			return nil, false
		}
		return n, declared == "number" || n == math.Trunc(n)
	case "object":
		var m map[string]any
		if json.Unmarshal([]byte(text), &m) != nil || m == nil {
			return nil, false
		}
		return m, true
	case "array":
		var a []any
		if json.Unmarshal([]byte(text), &a) != nil || a == nil {
			return nil, false
		}
		return a, true
	}
	return nil, false
}
