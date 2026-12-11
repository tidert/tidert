package server

import (
	"regexp"

	"github.com/tidert/tidert/runtime/internal/platform/hostenv"
)

var secretPlaceholderRe = regexp.MustCompile(`\{\{\s*secret\.([A-Za-z0-9_]+)\s*\}\}`)

var envPlaceholderRe = regexp.MustCompile(`\{\{\s*env\.([A-Za-z0-9_]+)\s*\}\}`)

type secretLookup func(key string) (string, bool)

func resolveSecretPlaceholders(v any, lookup secretLookup) any {
	if lookup == nil {
		return v
	}
	switch t := v.(type) {
	case string:
		s := secretPlaceholderRe.ReplaceAllStringFunc(t, func(match string) string {
			m := secretPlaceholderRe.FindStringSubmatch(match)
			if val, ok := lookup(m[1]); ok && val != "" {
				return val
			}
			return match
		})
		return envPlaceholderRe.ReplaceAllStringFunc(s, func(match string) string {
			m := envPlaceholderRe.FindStringSubmatch(match)
			if val, ok := lookup(m[1]); ok && val != "" {
				return val
			}
			if val, ok := hostenv.Lookup(m[1]); ok && val != "" {
				return val
			}
			return match
		})
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, vv := range t {
			out[k] = resolveSecretPlaceholders(vv, lookup)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, vv := range t {
			out[i] = resolveSecretPlaceholders(vv, lookup)
		}
		return out
	}
	return v
}
