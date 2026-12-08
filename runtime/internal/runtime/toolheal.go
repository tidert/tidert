package runtime

import (
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/application/toolname"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
)

func healToolArgs(spec *tool.Spec, toolName string, args map[string]any) bool {
	if spec == nil || args == nil {
		return false
	}
	declared := make(map[string]bool, len(spec.Params))
	for _, p := range spec.Params {
		declared[p.Name] = true
	}
	healed := false

	short := shortToolName(toolName)
	for _, p := range spec.Params {
		if !healableMissing(p, args) || p.Name == short {
			continue
		}
		if v, ok := args[short]; ok && !isBlankArg(v) {
			args[p.Name] = v
			if !declared[short] {
				delete(args, short)
			}
			healed = true
		}
	}

	missing := requiredStringHoles(spec, args)
	if len(missing) == 1 {
		var stray []string
		for k, v := range args {
			if !declared[k] && !isBlankArg(v) {
				stray = append(stray, k)
			}
		}
		if len(stray) == 1 {
			if _, isStr := args[stray[0]].(string); isStr {
				args[missing[0]] = args[stray[0]]
				delete(args, stray[0])
				healed = true
			}
		}
	}
	return healed
}

func healableMissing(p tool.ParamSpec, args map[string]any) bool {
	return p.Required && (p.Type == "string" || p.Type == "") && isBlankArg(args[p.Name])
}

func requiredStringHoles(spec *tool.Spec, args map[string]any) []string {
	var out []string
	for _, p := range spec.Params {
		if healableMissing(p, args) {
			out = append(out, p.Name)
		}
	}
	return out
}

func isBlankArg(v any) bool {
	if v == nil {
		return true
	}
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s) == ""
	}
	return false
}

func shortToolName(name string) string {
	n := toolname.Canonicalize(name)
	if i := strings.LastIndexByte(n, '.'); i >= 0 {
		return n[i+1:]
	}
	return n
}
