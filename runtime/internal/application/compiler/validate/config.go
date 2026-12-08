package validate

import (
	"fmt"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/catalog"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/diagnostic"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/suggest"
)

func CheckConfig(file string, def *schema.AppDefinition, cat *catalog.Catalog, bag *diagnostic.Bag) {
	if def.Tools == nil {
		return
	}
	for modID, block := range def.Tools.Modules {
		schemaMap, ok := cat.ConfigSchema(modID)
		if !ok || len(block.Config) == 0 {
			continue
		}
		path := fmt.Sprintf("tools.modules.%s.config", modID)
		checkConfigAgainstSchema(block.Config, schemaMap, path, bag)
	}
}

func checkConfigAgainstSchema(cfg, schemaMap map[string]any, path string, bag *diagnostic.Bag) {
	fields := schemaMap
	requiredSet := map[string]bool{}
	flagUnknown := true
	if props, ok := schemaMap["properties"].(map[string]any); ok {
		fields = props
		if ap, ok := schemaMap["additionalProperties"].(bool); ok {
			flagUnknown = !ap
		}
		if req, ok := schemaMap["required"].([]any); ok {
			for _, r := range req {
				if s, ok := r.(string); ok {
					requiredSet[s] = true
				}
			}
		}
	} else {
		for name, fieldRaw := range schemaMap {
			if field, _ := fieldRaw.(map[string]any); field != nil {
				if req, _ := field["required"].(bool); req {
					requiredSet[name] = true
				}
			}
		}
	}

	for name, value := range cfg {
		fieldRaw, ok := fields[name]
		if !ok {
			if !flagUnknown {
				continue
			}
			pool := make([]string, 0, len(fields))
			for k := range fields {
				pool = append(pool, k)
			}
			d := diagnostic.Errorf(diagnostic.CodeUnknownField, posUnknown,
				"%s.%s: unknown config field", path, name)
			if s, ok := suggest.Closest(name, pool, 2); ok {
				d = d.WithSuggestion(s, fmt.Sprintf("did you mean %q?", s))
			}
			bag.Add(d)
			continue
		}
		field, _ := fieldRaw.(map[string]any)
		if field == nil {
			continue
		}
		if acceptsSeveralShapes(field) {
			continue
		}
		expected, _ := field["type"].(string)
		if expected != "" {
			if err := matchScalarType(expected, value); err != nil {
				bag.Add(diagnostic.Errorf(diagnostic.CodeWrongType, posUnknown,
					"%s.%s: %s", path, name, err.Error()))
				continue
			}
		}
		if enum, ok := field["enum"].([]any); ok && len(enum) > 0 {
			if !inEnum(value, enum) {
				bag.Add(diagnostic.Errorf(diagnostic.CodeBadEnum, posUnknown,
					"%s.%s: %v not in enum %v", path, name, value, enum))
			}
		}
		descendInto(field, value, fmt.Sprintf("%s.%s", path, name), bag)
	}

	for name := range requiredSet {
		if _, ok := cfg[name]; !ok {
			bag.Add(diagnostic.Errorf(diagnostic.CodeMissingRequired, posUnknown,
				"%s.%s: missing required config field", path, name))
		}
	}
}

func descendInto(field map[string]any, value any, path string, bag *diagnostic.Bag) {
	if sub, ok := field["properties"].(map[string]any); ok && len(sub) > 0 {
		if child, ok := value.(map[string]any); ok {
			checkConfigAgainstSchema(child, field, path, bag)
		}
		return
	}
	items, ok := field["items"].(map[string]any)
	if !ok {
		return
	}
	if _, ok := items["properties"].(map[string]any); !ok {
		return
	}
	list, ok := value.([]any)
	if !ok {
		return
	}
	for i, elem := range list {
		child, ok := elem.(map[string]any)
		if !ok {
			continue
		}
		checkConfigAgainstSchema(child, items, fmt.Sprintf("%s[%d]", path, i), bag)
	}
}

func acceptsSeveralShapes(field map[string]any) bool {
	for _, key := range []string{"oneOf", "anyOf", "allOf", "not", "$ref", "$dynamicRef"} {
		if _, ok := field[key]; ok {
			return true
		}
	}
	if _, ok := field["type"].([]any); ok {
		return true
	}
	return false
}

func matchScalarType(expected string, value any) error {
	switch expected {
	case "any", "":
		return nil
	case "string", "url", "size", "duration":
		if _, ok := value.(string); !ok {
			return fmt.Errorf("expected %s, got %T", expected, value)
		}
	case "integer":
		switch value.(type) {
		case int, int32, int64, uint, uint32, uint64, float64:
		default:
			return fmt.Errorf("expected integer, got %T", value)
		}
	case "number":
		switch value.(type) {
		case int, int32, int64, uint, uint32, uint64, float32, float64:
		default:
			return fmt.Errorf("expected number, got %T", value)
		}
	case "boolean":
		if _, ok := value.(bool); !ok {
			return fmt.Errorf("expected boolean, got %T", value)
		}
	case "array", "string_list":
		if _, ok := value.([]any); !ok {
			return fmt.Errorf("expected array, got %T", value)
		}
	case "object", "map":
		if _, ok := value.(map[string]any); !ok {
			return fmt.Errorf("expected object, got %T", value)
		}
	}
	return nil
}
