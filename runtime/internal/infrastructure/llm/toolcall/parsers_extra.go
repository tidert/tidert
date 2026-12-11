package toolcall

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode"

	"github.com/tidert/tidert/runtime/internal/infrastructure/llm/jsonrepair"
)

func stringField(m map[string]any, keys ...string) string {
	for _, k := range keys {
		switch v := m[k].(type) {
		case string:
			if s := strings.TrimSpace(v); s != "" {
				return s
			}
		}
	}
	return ""
}

func firstPresent(m map[string]any, keys ...string) any {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			return v
		}
	}
	return nil
}

// isJSONValue reports whether raw parses as JSON, tolerating the double-encoded
// escaping models emit (same repair objToArgs applies) so a repairable tool
// body isn't rejected before objToArgs ever sees it.
func isJSONValue(raw string) bool {
	var v any
	if json.Unmarshal([]byte(raw), &v) == nil {
		return true
	}
	if repaired := jsonrepair.Strings(raw); repaired != raw {
		return json.Unmarshal([]byte(repaired), &v) == nil
	}
	return false
}

func callFromObject(m map[string]any) (Call, bool) {
	if m == nil {
		return Call{}, false
	}
	if fn, ok := m["function"].(map[string]any); ok {
		if c, ok := callFromObject(fn); ok {
			return c, true
		}
	}
	if fn, ok := m["function_call"].(map[string]any); ok {
		if c, ok := callFromObject(fn); ok {
			return c, true
		}
	}

	name := stringField(m, "name", "tool_name", "tool")
	if name == "" {
		return Call{}, false
	}
	args := firstPresent(m, "arguments", "parameters", "args", "input", "params")
	return Call{Name: name, Arguments: objToArgs(args)}, true
}

func jsonToolCalls(raw string) []Call {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var top any
	if json.Unmarshal([]byte(raw), &top) != nil {
		repaired := jsonrepair.Strings(raw)
		if repaired == raw || json.Unmarshal([]byte(repaired), &top) != nil {
			return nil
		}
	}
	return callsFromValue(top)
}

func callsFromValue(top any) []Call {
	switch t := top.(type) {
	case []any:
		var out []Call
		for _, e := range t {
			out = append(out, callsFromValue(e)...)
		}
		return out
	case map[string]any:
		if arr, ok := t["tool_calls"].([]any); ok {
			var out []Call
			for _, e := range arr {
				out = append(out, callsFromValue(e)...)
			}
			return out
		}
		if one, ok := t["tool_call"].(map[string]any); ok {
			if c, ok := callFromObject(one); ok {
				return []Call{c}
			}
		}
		if content, ok := t["content"].([]any); ok {
			var out []Call
			for _, e := range content {
				m, ok := e.(map[string]any)
				if !ok {
					continue
				}
				typ, _ := m["type"].(string)
				if typ == "tool_use" || typ == "function_call" || typ == "function" {
					if c, ok := callFromObject(m); ok {
						out = append(out, c)
					}
				}
			}
			if len(out) > 0 {
				return out
			}
		}
		if c, ok := callFromObject(t); ok {
			return []Call{c}
		}
	}
	return nil
}

// takeJSONValue extracts one complete JSON value starting at start (after optional whitespace).
func takeJSONValue(s string, start int) (raw string, end int, ok bool) {
	i := start
	for i < len(s) && unicode.IsSpace(rune(s[i])) {
		i++
	}
	if i >= len(s) {
		return "", start, false
	}
	switch s[i] {
	case '{', '[':
		depth := 0
		inStr := false
		esc := false
		for j := i; j < len(s); j++ {
			c := s[j]
			if inStr {
				if esc {
					esc = false
					continue
				}
				if c == '\\' {
					esc = true
					continue
				}
				if c == '"' {
					inStr = false
				}
				continue
			}
			switch c {
			case '"':
				inStr = true
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return s[i : j+1], j + 1, true
				}
			}
		}
		return "", start, false
	case '"':
		esc := false
		for j := i + 1; j < len(s); j++ {
			c := s[j]
			if esc {
				esc = false
				continue
			}
			if c == '\\' {
				esc = true
				continue
			}
			if c == '"' {
				return s[i : j+1], j + 1, true
			}
		}
		return "", start, false
	default:
		j := i
		for j < len(s) {
			c := s[j]
			if unicode.IsSpace(rune(c)) || c == ',' || c == '}' || c == ']' || c == ')' {
				break
			}
			j++
		}
		if j == i {
			return "", start, false
		}
		return s[i:j], j, true
	}
}

func extractLeadingJSONCalls(s string) ([]Call, string, bool) {
	idx := strings.IndexAny(s, "{[")
	if idx < 0 {
		return nil, s, false
	}
	raw, end, ok := takeJSONValue(s, idx)
	if !ok {
		return nil, s, false
	}
	calls := jsonToolCalls(raw)
	if len(calls) == 0 {
		return nil, s, false
	}
	cleaned := strings.TrimSpace(s[:idx] + s[end:])
	return calls, cleaned, true
}

func splitTopLevelCommas(s string) []string {
	var parts []string
	depth := 0
	inStr := false
	esc := false
	start := 0
	quote := byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inStr {
			if esc {
				esc = false
				continue
			}
			if c == '\\' {
				esc = true
				continue
			}
			if c == quote {
				inStr = false
			}
			continue
		}
		switch c {
		case '"', '\'':
			inStr = true
			quote = c
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				parts = append(parts, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	tail := strings.TrimSpace(s[start:])
	if tail != "" || len(parts) > 0 {
		parts = append(parts, tail)
	}
	return parts
}

var (
	reReactAction = regexp.MustCompile(`(?m)^Action:\s*([A-Za-z0-9_.\-]+)\s*$`)
	reReactInput  = regexp.MustCompile(`(?i)^(?:Action\s+Input|Arguments):\s*(.*)$`)
)

type reactAction struct{}

func (reactAction) Name() string { return "react_action" }

func (reactAction) Parse(content string) ([]Call, string, bool) {
	lines := strings.Split(content, "\n")
	var calls []Call
	var drop map[int]bool
	drop = map[int]bool{}
	for i, line := range lines {
		m := reReactAction.FindStringSubmatch(strings.TrimRight(line, "\r"))
		if m == nil {
			continue
		}
		name := strings.TrimSpace(m[1])
		if name == "" || i+1 >= len(lines) {
			continue
		}
		next := strings.TrimRight(lines[i+1], "\r")
		im := reReactInput.FindStringSubmatch(strings.TrimSpace(next))
		if im == nil {
			continue
		}
		rest := im[1]
		argsRaw := rest
		consumedThru := i + 1
		joined := rest
		if raw, end, ok := takeJSONValue(joined, 0); ok {
			argsRaw = raw
			// If JSON spans further lines, keep consuming.
			offset := end
			for offset >= len(joined) && consumedThru+1 < len(lines) {
				consumedThru++
				joined += "\n" + strings.TrimRight(lines[consumedThru], "\r")
				if raw2, end2, ok2 := takeJSONValue(joined, 0); ok2 {
					argsRaw = raw2
					offset = end2
					if offset < len(joined) {
						break
					}
				} else {
					break
				}
			}
			_ = offset
		} else if strings.TrimSpace(rest) == "" || strings.HasPrefix(strings.TrimSpace(rest), "{") || strings.HasPrefix(strings.TrimSpace(rest), "[") {
			// Multiline JSON starting on following lines or incomplete on this line.
			joined = rest
			found := false
			for j := i + 2; j < len(lines); j++ {
				joined += "\n" + strings.TrimRight(lines[j], "\r")
				if raw, _, ok := takeJSONValue(joined, 0); ok {
					argsRaw = raw
					consumedThru = j
					found = true
					break
				}
			}
			if !found && strings.TrimSpace(rest) != "" {
				argsRaw = rest
			} else if !found {
				continue
			}
		}
		calls = append(calls, Call{Name: name, Arguments: objToArgs(argsRaw)})
		for k := i; k <= consumedThru; k++ {
			drop[k] = true
		}
	}
	if len(calls) == 0 {
		return nil, content, false
	}
	var kept []string
	for i, line := range lines {
		if !drop[i] {
			kept = append(kept, line)
		}
	}
	return calls, strings.TrimSpace(strings.Join(kept, "\n")), true
}

var (
	reQwenFn   = regexp.MustCompile(`✿FUNCTION✿\s*([A-Za-z0-9_.\-]+)`)
	reQwenArgs = regexp.MustCompile(`✿ARGS✿\s*`)
)

type qwenSpecial struct{}

func (qwenSpecial) Name() string { return "qwen_special" }

func (qwenSpecial) Parse(content string) ([]Call, string, bool) {
	fn := reQwenFn.FindStringSubmatchIndex(content)
	if fn == nil {
		return nil, content, false
	}
	name := strings.TrimSpace(content[fn[2]:fn[3]])
	args := map[string]any{}
	cleaned := content
	argsLoc := reQwenArgs.FindStringIndex(content)
	endCut := fn[1]
	if argsLoc != nil && argsLoc[0] >= fn[1] {
		if raw, end, ok := takeJSONValue(content, argsLoc[1]); ok {
			args = objToArgs(raw)
			endCut = end
		} else {
			endCut = argsLoc[1]
		}
	}
	// Strip from FUNCTION marker through args (and trailing result marker line if present).
	start := fn[0]
	rest := content[endCut:]
	if idx := strings.Index(rest, "✿"); idx >= 0 && idx < 8 {
		// swallow nearby trailing special markers on same/next token
		j := 0
		for j < len(rest) {
			if strings.HasPrefix(rest[j:], "✿") {
				k := strings.Index(rest[j+len("✿"):], "✿")
				if k < 0 {
					break
				}
				j = j + len("✿") + k + len("✿")
				continue
			}
			if rest[j] == '\n' {
				j++
				break
			}
			if !unicode.IsSpace(rune(rest[j])) {
				break
			}
			j++
		}
		endCut += j
	}
	cleaned = strings.TrimSpace(content[:start] + content[endCut:])
	return []Call{{Name: name, Arguments: args}}, cleaned, true
}

var rePythonTag = regexp.MustCompile(`<\|python_tag\|>`)

type llamaPythonTag struct{}

func (llamaPythonTag) Name() string { return "llama_python_tag" }

func (llamaPythonTag) Parse(content string) ([]Call, string, bool) {
	loc := rePythonTag.FindStringIndex(content)
	if loc == nil {
		return nil, content, false
	}
	raw, end, ok := takeJSONValue(content, loc[1])
	if !ok {
		return nil, content, false
	}
	calls := jsonToolCalls(raw)
	if len(calls) == 0 {
		return nil, content, false
	}
	cleaned := strings.TrimSpace(content[:loc[0]] + content[end:])
	return calls, cleaned, true
}

var reBracketToolCalls = regexp.MustCompile(`(?i)\[TOOL_CALLS\]`)

type bracketToolCalls struct{}

func (bracketToolCalls) Name() string { return "bracket_tool_calls" }

func (bracketToolCalls) Parse(content string) ([]Call, string, bool) {
	loc := reBracketToolCalls.FindStringIndex(content)
	if loc == nil {
		return nil, content, false
	}
	raw, end, ok := takeJSONValue(content, loc[1])
	if !ok {
		return nil, content, false
	}
	calls := jsonToolCalls(raw)
	if len(calls) == 0 {
		return nil, content, false
	}
	cleaned := strings.TrimSpace(content[:loc[0]] + content[end:])
	return calls, cleaned, true
}

var reCalledTools = regexp.MustCompile(`(?i)\[Called tools:\s*(.*)\]`)

type calledToolsLog struct{}

func (calledToolsLog) Name() string { return "called_tools_log" }

func (calledToolsLog) Parse(content string) ([]Call, string, bool) {
	m := reCalledTools.FindStringSubmatchIndex(content)
	if m == nil {
		return nil, content, false
	}
	inner := content[m[2]:m[3]]
	parts := splitTopLevelCommas(inner)
	var calls []Call
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		c, ok := parsePythonicCall(p)
		if !ok {
			continue
		}
		calls = append(calls, c)
	}
	if len(calls) == 0 {
		return nil, content, false
	}
	cleaned := strings.TrimSpace(content[:m[0]] + content[m[1]:])
	return calls, cleaned, true
}

var reNamedToolOpen = regexp.MustCompile(`(?i)<((?:minimax:)?(?:tool_call|toolcall|tool|function))(\s+[^>]*?)?>`)

type namedToolXML struct{}

func (namedToolXML) Name() string { return "named_tool_xml" }

func (namedToolXML) Parse(content string) ([]Call, string, bool) {
	var calls []Call
	cleaned := content
	searchFrom := 0
	for {
		loc := reNamedToolOpen.FindStringSubmatchIndex(cleaned[searchFrom:])
		if loc == nil {
			break
		}
		abs := func(i int) int { return searchFrom + i }
		fullOpenEnd := abs(loc[1])
		tagName := cleaned[abs(loc[2]):abs(loc[3])]
		attr := ""
		if loc[4] >= 0 {
			attr = cleaned[abs(loc[4]):abs(loc[5])]
		}
		name := extractNameAttr(attr)
		closeTag := "</" + tagName + ">"
		closeIdx := strings.Index(strings.ToLower(cleaned[fullOpenEnd:]), strings.ToLower(closeTag))
		var body string
		var fullEnd int
		if closeIdx >= 0 {
			body = cleaned[fullOpenEnd : fullOpenEnd+closeIdx]
			fullEnd = fullOpenEnd + closeIdx + len(closeTag)
		} else {
			body = cleaned[fullOpenEnd:]
			fullEnd = len(cleaned)
		}
		body = strings.TrimSpace(body)
		var c Call
		ok := false
		if name != "" {
			if body == "" {
				c = Call{Name: name, Arguments: map[string]any{}}
				ok = true
			} else if strings.HasPrefix(body, "{") || strings.HasPrefix(body, "[") {
				if raw, _, tok := takeJSONValue(body, 0); tok {
					c = Call{Name: name, Arguments: objToArgs(raw)}
					ok = true
				} else {
					c = Call{Name: name, Arguments: objToArgs(body)}
					ok = true
				}
			} else {
				c = Call{Name: name, Arguments: objToArgs(body)}
				ok = true
			}
		} else if strings.EqualFold(tagName, "toolcall") || strings.EqualFold(tagName, "tool_call") {
			if cs := jsonToolCalls(body); len(cs) > 0 {
				c = cs[0]
				ok = true
				if len(cs) > 1 {
					calls = append(calls, cs...)
					cleaned = cleaned[:abs(loc[0])] + cleaned[fullEnd:]
					searchFrom = abs(loc[0])
					continue
				}
			}
		}
		if ok {
			calls = append(calls, c)
			cleaned = cleaned[:abs(loc[0])] + cleaned[fullEnd:]
			searchFrom = abs(loc[0])
			continue
		}
		searchFrom = fullOpenEnd
	}
	if len(calls) == 0 {
		return nil, content, false
	}
	return calls, strings.TrimSpace(cleaned), true
}

func extractNameAttr(attr string) string {
	attr = strings.TrimSpace(attr)
	if attr == "" {
		return ""
	}
	re := regexp.MustCompile(`(?i)\bname\s*=\s*"([^"]+)"`)
	if m := re.FindStringSubmatch(attr); m != nil {
		return strings.TrimSpace(m[1])
	}
	re2 := regexp.MustCompile(`(?i)\bname\s*=\s*'([^']+)'`)
	if m := re2.FindStringSubmatch(attr); m != nil {
		return strings.TrimSpace(m[1])
	}
	return ""
}

var (
	reTagNamed = regexp.MustCompile(`(?s)<([A-Za-z][A-Za-z0-9_.\-]*)>(\s*\{.*?\})\s*</([A-Za-z][A-Za-z0-9_.\-]*)>`)
	htmlNoise  = map[string]bool{
		"html": true, "head": true, "body": true, "div": true, "span": true, "p": true,
		"a": true, "b": true, "i": true, "u": true, "ul": true, "ol": true, "li": true,
		"table": true, "tr": true, "td": true, "th": true, "thead": true, "tbody": true,
		"script": true, "style": true, "pre": true, "code": true, "br": true, "hr": true,
		"img": true, "form": true, "input": true, "button": true, "section": true,
		"article": true, "header": true, "footer": true, "nav": true, "main": true,
		"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
		"strong": true, "em": true, "label": true, "textarea": true, "select": true,
	}
)

type tagNamedJSON struct{}

func (tagNamedJSON) Name() string { return "tag_named_json" }

func (tagNamedJSON) Parse(content string) ([]Call, string, bool) {
	matches := reTagNamed.FindAllStringSubmatchIndex(content, -1)
	if len(matches) == 0 {
		// Manual scan without non-greedy backref dependency for mismatched tags.
		return parseTagNamedManual(content)
	}
	var calls []Call
	cleaned := content
	// Process from end so indices stay valid when cutting.
	for i := len(matches) - 1; i >= 0; i-- {
		m := matches[i]
		openName := content[m[2]:m[3]]
		closeName := content[m[6]:m[7]]
		if !strings.EqualFold(openName, closeName) {
			continue
		}
		if !isToolishTagName(openName) {
			continue
		}
		body := strings.TrimSpace(content[m[4]:m[5]])
		raw, _, ok := takeJSONValue(body, 0)
		if !ok {
			continue
		}
		if !isJSONValue(raw) {
			continue
		}
		args := objToArgs(raw)
		calls = append([]Call{{Name: openName, Arguments: args}}, calls...)
		cleaned = cleaned[:m[0]] + cleaned[m[1]:]
	}
	if len(calls) == 0 {
		return parseTagNamedManual(content)
	}
	return calls, strings.TrimSpace(cleaned), true
}

func parseTagNamedManual(content string) ([]Call, string, bool) {
	reOpen := regexp.MustCompile(`<([A-Za-z][A-Za-z0-9_.\-]*)>`)
	var calls []Call
	cleaned := content
	searchFrom := 0
	for {
		loc := reOpen.FindStringSubmatchIndex(cleaned[searchFrom:])
		if loc == nil {
			break
		}
		abs := func(i int) int { return searchFrom + i }
		name := cleaned[abs(loc[2]):abs(loc[3])]
		openEnd := abs(loc[1])
		if !isToolishTagName(name) {
			searchFrom = openEnd
			continue
		}
		closeTag := "</" + name + ">"
		closeIdx := strings.Index(cleaned[openEnd:], closeTag)
		if closeIdx < 0 {
			// case-insensitive close
			lower := strings.ToLower(cleaned[openEnd:])
			ci := strings.Index(lower, strings.ToLower(closeTag))
			if ci < 0 {
				searchFrom = openEnd
				continue
			}
			closeIdx = ci
			closeTag = cleaned[openEnd+ci : openEnd+ci+len(closeTag)]
		}
		body := strings.TrimSpace(cleaned[openEnd : openEnd+closeIdx])
		raw, _, ok := takeJSONValue(body, 0)
		if !ok {
			searchFrom = openEnd
			continue
		}
		if !isJSONValue(raw) {
			searchFrom = openEnd
			continue
		}
		fullEnd := openEnd + closeIdx + len(closeTag)
		calls = append(calls, Call{Name: name, Arguments: objToArgs(raw)})
		cleaned = cleaned[:abs(loc[0])] + cleaned[fullEnd:]
		searchFrom = abs(loc[0])
	}
	if len(calls) == 0 {
		return nil, content, false
	}
	return calls, strings.TrimSpace(cleaned), true
}

func isToolishTagName(name string) bool {
	if htmlNoise[strings.ToLower(name)] {
		return false
	}
	for _, c := range name {
		if c == '.' || c == '_' || c == '-' {
			return true
		}
	}
	// CamelCase: has an uppercase letter after the first rune.
	runes := []rune(name)
	if len(runes) < 2 {
		return false
	}
	for i := 1; i < len(runes); i++ {
		if unicode.IsUpper(runes[i]) {
			return true
		}
	}
	return false
}

var pyReject = map[string]bool{
	"print": true, "len": true, "str": true, "int": true, "float": true,
	"list": true, "dict": true, "set": true, "tuple": true, "type": true,
	"id": true, "open": true, "input": true, "range": true, "sum": true,
	"min": true, "max": true, "abs": true, "bool": true,
}

type pythonicCalls struct{}

func (pythonicCalls) Name() string { return "pythonic" }

func (pythonicCalls) Parse(content string) ([]Call, string, bool) {
	if start, end, inner, ok := findPythonicList(content); ok {
		parts := splitTopLevelCommas(inner)
		var calls []Call
		for _, p := range parts {
			c, ok := parsePythonicCall(strings.TrimSpace(p))
			if !ok {
				return nil, content, false
			}
			calls = append(calls, c)
		}
		if len(calls) == 0 {
			return nil, content, false
		}
		cleaned := strings.TrimSpace(content[:start] + content[end:])
		return calls, cleaned, true
	}
	// Whole-content / whole-line single call (avoid mid-sentence matches).
	t := strings.TrimSpace(content)
	if c, ok := parsePythonicCall(t); ok {
		return []Call{c}, "", true
	}
	for _, line := range strings.Split(content, "\n") {
		trim := strings.TrimSpace(line)
		if c, ok := parsePythonicCall(trim); ok {
			cleaned := strings.TrimSpace(strings.Replace(content, line, "", 1))
			return []Call{c}, cleaned, true
		}
	}
	return nil, content, false
}

// findPythonicList locates a top-level [call(...), ...] span.
func findPythonicList(content string) (start, end int, inner string, ok bool) {
	for i := 0; i < len(content); i++ {
		if content[i] != '[' {
			continue
		}
		// Must look like a call list: next non-space is an identifier.
		j := i + 1
		for j < len(content) && unicode.IsSpace(rune(content[j])) {
			j++
		}
		if j >= len(content) || !(unicode.IsLetter(rune(content[j])) || content[j] == '_') {
			continue
		}
		depth := 0
		inStr := false
		esc := false
		quote := byte(0)
		for k := i; k < len(content); k++ {
			c := content[k]
			if inStr {
				if esc {
					esc = false
					continue
				}
				if c == '\\' {
					esc = true
					continue
				}
				if c == quote {
					inStr = false
				}
				continue
			}
			switch c {
			case '"', '\'':
				inStr = true
				quote = c
			case '[':
				depth++
			case ']':
				depth--
				if depth == 0 {
					inner = content[i+1 : k]
					// Require at least one '(' so we don't steal JSON arrays.
					if !strings.Contains(inner, "(") {
						break
					}
					return i, k + 1, inner, true
				}
			}
		}
	}
	return 0, 0, "", false
}

func parsePythonicCall(s string) (Call, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Call{}, false
	}
	open := strings.IndexByte(s, '(')
	if open <= 0 || !strings.HasSuffix(s, ")") {
		return Call{}, false
	}
	name := strings.TrimSpace(s[:open])
	if name == "" || !isIdentPath(name) {
		return Call{}, false
	}
	base := name
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		base = name[i+1:]
	}
	if pyReject[base] || pyReject[name] {
		return Call{}, false
	}
	inner := s[open+1 : len(s)-1]
	args, ok := parsePythonicArgs(inner)
	if !ok {
		return Call{}, false
	}
	return Call{Name: name, Arguments: args}, true
}

func isIdentPath(s string) bool {
	if s == "" {
		return false
	}
	for i, c := range s {
		if c == '.' || c == '_' {
			continue
		}
		if i == 0 && unicode.IsDigit(c) {
			return false
		}
		if !unicode.IsLetter(c) && !unicode.IsDigit(c) {
			return false
		}
	}
	return unicode.IsLetter(rune(s[0])) || s[0] == '_'
}

func parsePythonicArgs(inner string) (map[string]any, bool) {
	inner = strings.TrimSpace(inner)
	args := map[string]any{}
	if inner == "" {
		return args, true
	}
	// Positional single JSON object: ({"a":1}) or {"a":1}
	if strings.HasPrefix(inner, "{") {
		if raw, end, ok := takeJSONValue(inner, 0); ok && strings.TrimSpace(inner[end:]) == "" {
			return objToArgs(raw), true
		}
	}
	parts := splitTopLevelCommas(inner)
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		eq := -1
		depth := 0
		inStr := false
		esc := false
		quote := byte(0)
		for i := 0; i < len(p); i++ {
			c := p[i]
			if inStr {
				if esc {
					esc = false
					continue
				}
				if c == '\\' {
					esc = true
					continue
				}
				if c == quote {
					inStr = false
				}
				continue
			}
			switch c {
			case '"', '\'':
				inStr = true
				quote = c
			case '(', '[', '{':
				depth++
			case ')', ']', '}':
				if depth > 0 {
					depth--
				}
			case '=':
				if depth == 0 {
					eq = i
					i = len(p)
				}
			}
		}
		if eq <= 0 {
			// Allow a solitary positional JSON object among parts.
			if len(parts) == 1 && strings.HasPrefix(p, "{") {
				if raw, end, ok := takeJSONValue(p, 0); ok && strings.TrimSpace(p[end:]) == "" {
					return objToArgs(raw), true
				}
			}
			return nil, false
		}
		key := strings.TrimSpace(p[:eq])
		val := strings.TrimSpace(p[eq+1:])
		if key == "" || !isIdentPath(key) || strings.Contains(key, ".") {
			return nil, false
		}
		args[key] = coercePyValue(val)
	}
	return args, true
}

func coercePyValue(s string) any {
	s = strings.TrimSpace(s)
	switch s {
	case "True", "true":
		return true
	case "False", "false":
		return false
	case "None", "null":
		return nil
	}
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			inner := s[1 : len(s)-1]
			inner = strings.ReplaceAll(inner, `\"`, `"`)
			inner = strings.ReplaceAll(inner, `\'`, `'`)
			return inner
		}
	}
	return coerceValue(s)
}

var (
	reToolcallTag = regexp.MustCompile(`(?si)<toolcall>\s*(\{.*?\})\s*</toolcall>`)
	reToolcallBlk = regexp.MustCompile(`(?si)<toolcall>.*?</toolcall>`)
)

type toolcallTagJSON struct{}

func (toolcallTagJSON) Name() string { return "toolcall_tag_json" }

func (toolcallTagJSON) Parse(content string) ([]Call, string, bool) {
	matches := reToolcallTag.FindAllStringSubmatch(content, -1)
	if len(matches) == 0 {
		// Fallback: open/close without relying on non-greedy JSON.
		lower := strings.ToLower(content)
		start := strings.Index(lower, "<toolcall>")
		if start < 0 {
			return nil, content, false
		}
		bodyStart := start + len("<toolcall>")
		endRel := strings.Index(lower[bodyStart:], "</toolcall>")
		if endRel < 0 {
			raw, end, ok := takeJSONValue(content, bodyStart)
			if !ok {
				return nil, content, false
			}
			calls := jsonToolCalls(raw)
			if len(calls) == 0 {
				return nil, content, false
			}
			return calls, strings.TrimSpace(content[:start] + content[end:]), true
		}
		body := strings.TrimSpace(content[bodyStart : bodyStart+endRel])
		calls := jsonToolCalls(body)
		if len(calls) == 0 {
			if raw, _, ok := takeJSONValue(body, 0); ok {
				calls = jsonToolCalls(raw)
			}
		}
		if len(calls) == 0 {
			return nil, content, false
		}
		fullEnd := bodyStart + endRel + len("</toolcall>")
		return calls, strings.TrimSpace(content[:start] + content[fullEnd:]), true
	}
	var calls []Call
	for _, m := range matches {
		calls = append(calls, jsonToolCalls(m[1])...)
	}
	if len(calls) == 0 {
		return nil, content, false
	}
	cleaned := reToolcallBlk.ReplaceAllString(content, "")
	return calls, strings.TrimSpace(cleaned), true
}

var (
	reGLMExec = regexp.MustCompile(`(?im)^(?:execute|tool_call):\s*([A-Za-z0-9_.\-]+)\s*$`)
	reGLMArgs = regexp.MustCompile(`(?im)^args:\s*(.*)$`)
)

type glmExecute struct{}

func (glmExecute) Name() string { return "glm_execute" }

func (glmExecute) Parse(content string) ([]Call, string, bool) {
	lines := strings.Split(content, "\n")
	var calls []Call
	drop := map[int]bool{}
	for i, line := range lines {
		m := reGLMExec.FindStringSubmatch(strings.TrimRight(line, "\r"))
		if m == nil {
			continue
		}
		name := strings.TrimSpace(m[1])
		if name == "" || i+1 >= len(lines) {
			continue
		}
		am := reGLMArgs.FindStringSubmatch(strings.TrimRight(lines[i+1], "\r"))
		if am == nil {
			continue
		}
		joined := am[1]
		argsRaw := joined
		consumed := i + 1
		if raw, end, ok := takeJSONValue(joined, 0); ok {
			argsRaw = raw
			offset := end
			for offset >= len(joined) && consumed+1 < len(lines) {
				consumed++
				joined += "\n" + strings.TrimRight(lines[consumed], "\r")
				if raw2, end2, ok2 := takeJSONValue(joined, 0); ok2 {
					argsRaw = raw2
					offset = end2
					if offset < len(joined) {
						break
					}
				} else {
					break
				}
			}
		} else if strings.HasPrefix(strings.TrimSpace(joined), "{") || strings.TrimSpace(joined) == "" {
			found := false
			for j := i + 2; j < len(lines); j++ {
				joined += "\n" + strings.TrimRight(lines[j], "\r")
				if raw, _, ok := takeJSONValue(joined, 0); ok {
					argsRaw = raw
					consumed = j
					found = true
					break
				}
			}
			if !found && strings.TrimSpace(am[1]) == "" {
				continue
			}
			if !found {
				argsRaw = am[1]
			}
		}
		calls = append(calls, Call{Name: name, Arguments: objToArgs(argsRaw)})
		for k := i; k <= consumed; k++ {
			drop[k] = true
		}
	}
	if len(calls) == 0 {
		return nil, content, false
	}
	var kept []string
	for i, line := range lines {
		if !drop[i] {
			kept = append(kept, line)
		}
	}
	return calls, strings.TrimSpace(strings.Join(kept, "\n")), true
}
