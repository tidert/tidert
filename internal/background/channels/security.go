package channels

import (
	"regexp"
	"strings"
)

const (
	maxSanitizeDepth = 10
	maxStringLen     = 10000
	maxDictKeys      = 200
	maxListItems     = 500
)

var dangerousKeys = map[string]struct{}{
	"__proto__": {}, "__class__": {}, "__import__": {}, "constructor": {},
	"__globals__": {}, "__builtins__": {}, "__subclasses__": {},
}

func isDangerousKey(k string) bool {
	if _, bad := dangerousKeys[k]; bad {
		return true
	}
	return strings.HasPrefix(k, "__") || strings.Contains(k, "$$")
}

func SanitizePayload(p map[string]any) map[string]any {
	if p == nil {
		return map[string]any{}
	}
	out, _ := sanitizeValue(p, 0).(map[string]any)
	if out == nil {
		return map[string]any{}
	}
	return out
}

func sanitizeValue(v any, depth int) any {
	if depth > maxSanitizeDepth {
		return nil
	}
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any)
		n := 0
		for k, val := range x {
			if n >= maxDictKeys {
				break
			}
			if isDangerousKey(k) {
				continue
			}
			out[k] = sanitizeValue(val, depth+1)
			n++
		}
		return out
	case map[any]any:
		out := make(map[string]any)
		n := 0
		for k, val := range x {
			if n >= maxDictKeys {
				break
			}
			ks, ok := k.(string)
			if !ok || isDangerousKey(ks) {
				continue
			}
			out[ks] = sanitizeValue(val, depth+1)
			n++
		}
		return out
	case []any:
		out := make([]any, 0, len(x))
		for i, val := range x {
			if i >= maxListItems {
				break
			}
			out = append(out, sanitizeValue(val, depth+1))
		}
		return out
	case string:
		if len(x) > maxStringLen {
			return x[:maxStringLen]
		}
		return x
	default:
		return v
	}
}

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`sk-ant-[A-Za-z0-9_\-]{20,}`),
	regexp.MustCompile(`sk-[A-Za-z0-9_\-]{20,}`),
	regexp.MustCompile(`xox[baprs]-[A-Za-z0-9\-]{10,}`),
	regexp.MustCompile(`ghp_[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`glpat-[A-Za-z0-9_\-]{16,}`),
	regexp.MustCompile(`AKIA[0-9A-Z]{16}`),
	regexp.MustCompile(`eyJ[A-Za-z0-9_\-]+\.[A-Za-z0-9_\-]+\.[A-Za-z0-9_\-]+`),
	regexp.MustCompile(`(?i)\b(?:Bearer|Basic)\s+[A-Za-z0-9._\-+/=]{8,}`),
	regexp.MustCompile(`dk_[A-Za-z0-9]{16,}`),
}

const redaction = "***"

func FilterSecrets(s string) string {
	if s == "" {
		return s
	}
	for _, re := range secretPatterns {
		s = re.ReplaceAllString(s, redaction)
	}
	return s
}

func FilterSecretsIn(v any) any {
	switch x := v.(type) {
	case string:
		return FilterSecrets(x)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = FilterSecretsIn(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = FilterSecretsIn(e)
		}
		return out
	default:
		return v
	}
}
