package server

import (
	"path/filepath"
	"strings"
)

func paramsInFolder(v any, folder string) any {
	if folder == "" {
		return v
	}
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = paramsInFolder(val, folder)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = paramsInFolder(val, folder)
		}
		return out
	case string:
		if !filepath.IsAbs(x) {
			return x
		}
		rel, err := filepath.Rel(folder, x)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return x
		}
		return filepath.ToSlash(rel)
	}
	return v
}
