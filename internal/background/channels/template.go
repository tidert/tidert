package channels

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

const maxRenderBytes = 262144

var tmplRe = regexp.MustCompile(`\{\{\s*(.+?)\s*\}\}`)

func Render(tmpl string, scope map[string]any) string {
	if tmpl == "" || !strings.Contains(tmpl, "{{") {
		return clip(tmpl)
	}
	out := tmplRe.ReplaceAllStringFunc(tmpl, func(m string) string {
		expr := strings.TrimSpace(tmplRe.FindStringSubmatch(m)[1])
		if isRuntimeBlocked(expr) {
			return ""
		}
		v, ok := resolveDotpath(scope, expr)
		if !ok {
			return ""
		}
		return stringify(v)
	})
	return clip(out)
}

func isRuntimeBlocked(expr string) bool {
	return strings.HasPrefix(expr, "secret.") || expr == "secret" ||
		strings.HasPrefix(expr, "env.") || expr == "env"
}

func clip(s string) string {
	if len(s) > maxRenderBytes {
		return s[:maxRenderBytes]
	}
	return s
}

func resolveDotpath(root any, path string) (any, bool) {
	cur := root
	for _, seg := range strings.Split(path, ".") {
		if seg == "" {
			return nil, false
		}
		switch c := cur.(type) {
		case map[string]any:
			v, ok := c[seg]
			if !ok {
				return nil, false
			}
			cur = v
		case map[any]any:
			v, ok := c[seg]
			if !ok {
				return nil, false
			}
			cur = v
		case []any:
			i, err := strconv.Atoi(seg)
			if err != nil || i < 0 || i >= len(c) {
				return nil, false
			}
			cur = c[i]
		default:
			return nil, false
		}
	}
	return cur, true
}

func stringify(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(x), 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	default:
		// A map/slice reference (e.g. a whole-payload dump: {{event.payload}},
		// or a nested object a caller's own webhook body happened to put a
		// field under) used to silently render as "" here - indistinguishable
		// from the path not existing at all, and the one thing every default
		// "dump everything" template (webhook's catch-all) actually
		// relies on. JSON is the only representation that's both lossless and
		// safe to drop straight into an LLM prompt.
		b, err := json.Marshal(x)
		if err != nil {
			return ""
		}
		return string(b)
	}
}
