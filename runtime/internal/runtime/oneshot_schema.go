package runtime

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
)

func validateOneShotInput(input *schema.InputConfig, raw string) error {
	if input == nil {
		return nil
	}
	required := input.Required == nil || *input.Required
	if required && strings.TrimSpace(raw) == "" {
		return ErrOneShotInputRequired
	}
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	switch input.Type {
	case "", schema.InputText, schema.InputAny:
		return nil
	case schema.InputJSON:
		var v any
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return fmt.Errorf("%w: not valid JSON: %v", ErrOneShotInputInvalid, err)
		}
		return nil
	default:
		return fmt.Errorf("%w: %q", ErrOneShotInputUnsupported, input.Type)
	}
}

func validateOneShotOutput(output *schema.OutputConfig, raw string) (any, error) {
	var parsed any
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nil, fmt.Errorf("not valid JSON: %w", err)
	}
	if output == nil || len(output.SchemaDef) == 0 {
		return parsed, nil
	}
	if err := matchJSONSchema(output.SchemaDef, parsed); err != nil {
		return nil, err
	}
	return parsed, nil
}

func matchJSONSchema(def map[string]any, value any) error {
	wantType, _ := def["type"].(string)
	if wantType != "" && !jsonTypeMatches(wantType, value) {
		return fmt.Errorf("expected type %q, got %s", wantType, jsonTypeName(value))
	}

	obj, isObj := value.(map[string]any)
	if !isObj {
		return nil
	}

	if required, ok := def["required"].([]any); ok {
		for _, r := range required {
			name, _ := r.(string)
			if name == "" {
				continue
			}
			if _, present := obj[name]; !present {
				return fmt.Errorf("missing required field %q", name)
			}
		}
	}

	props, _ := def["properties"].(map[string]any)
	for name, fieldVal := range obj {
		fieldDef, ok := props[name].(map[string]any)
		if !ok {
			continue
		}
		fieldType, _ := fieldDef["type"].(string)
		if fieldType != "" && !jsonTypeMatches(fieldType, fieldVal) {
			return fmt.Errorf("field %q: expected type %q, got %s", name, fieldType, jsonTypeName(fieldVal))
		}
	}
	return nil
}

func jsonTypeMatches(want string, value any) bool {
	switch want {
	case "object":
		_, ok := value.(map[string]any)
		return ok
	case "array":
		_, ok := value.([]any)
		return ok
	case "string":
		_, ok := value.(string)
		return ok
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "number":
		_, ok := value.(float64)
		return ok
	case "integer":
		f, ok := value.(float64)
		return ok && f == float64(int64(f))
	default:
		return true
	}
}

func jsonTypeName(value any) string {
	switch value.(type) {
	case nil:
		return "null"
	case map[string]any:
		return "object"
	case []any:
		return "array"
	case string:
		return "string"
	case bool:
		return "boolean"
	case float64:
		return "number"
	default:
		return "unknown"
	}
}
