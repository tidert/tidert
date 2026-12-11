package toolcall

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/tidert/tidert/runtime/internal/infrastructure/llm/jsonrepair"
)

func coerceValue(s string) any {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	var v any
	if json.Unmarshal([]byte(s), &v) == nil {
		return v
	}
	return s
}

func objToArgs(v any) map[string]any {
	switch t := v.(type) {
	case map[string]any:
		return t
	case string:
		if m, ok := unmarshalObject(t); ok {
			return m
		}
	}
	return map[string]any{}
}

// unmarshalObject parses a JSON object, retrying with jsonrepair when a model
// double-encodes a shell command and breaks the JSON. Single "parse or repair"
// entry point for the text-format tool-call parsers, so a broken payload never
// silently drops the whole object.
func unmarshalObject(s string) (map[string]any, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, false
	}
	var m map[string]any
	if json.Unmarshal([]byte(s), &m) == nil {
		return m, true
	}
	if repaired := jsonrepair.Strings(s); repaired != s {
		if json.Unmarshal([]byte(repaired), &m) == nil {
			return m, true
		}
	}
	return nil, false
}

var (
	reInvoke      = regexp.MustCompile(`(?s)<invoke\s+name="([^"]+)"\s*>(.*?)</invoke>`)
	reParameter   = regexp.MustCompile(`(?s)<parameter\s+name="([^"]+)"[^>]*>(.*?)</parameter>`)
	reFnCallsBlk  = regexp.MustCompile(`(?s)<function_calls>.*?</function_calls>`)
	reInvokeBlk   = regexp.MustCompile(`(?s)<invoke\s.*?</invoke>`)
	reFnCallsOpen = regexp.MustCompile(`(?s)<function_calls>.*$`)
)

type anthropicXML struct{}

func (anthropicXML) Name() string { return "anthropic_xml" }

func (anthropicXML) Parse(content string) ([]Call, string, bool) {
	invokes := reInvoke.FindAllStringSubmatch(content, -1)
	if len(invokes) == 0 {
		return nil, content, false
	}
	calls := make([]Call, 0, len(invokes))
	for _, inv := range invokes {
		name := strings.TrimSpace(inv[1])
		if name == "" {
			continue
		}
		args := map[string]any{}
		for _, p := range reParameter.FindAllStringSubmatch(inv[2], -1) {
			if key := strings.TrimSpace(p[1]); key != "" {
				args[key] = coerceValue(p[2])
			}
		}
		calls = append(calls, Call{Name: name, Arguments: args})
	}
	if len(calls) == 0 {
		return nil, content, false
	}
	cleaned := reFnCallsBlk.ReplaceAllString(content, "")
	cleaned = reInvokeBlk.ReplaceAllString(cleaned, "")
	cleaned = reFnCallsOpen.ReplaceAllString(cleaned, "")
	return calls, cleaned, true
}

var (
	reDSCall = regexp.MustCompile(`(?s)<｜tool▁call▁begin｜>(.*?)<｜tool▁call▁end｜>`)
	reDSName = regexp.MustCompile(`(?s)<｜tool▁sep｜>\s*([^\n` + "`" + `]+)`)
	// GREEDY (.*), not (.*?): a big file's content in the args (code/markdown)
	// contains its own ``` fences, and a non-greedy match stopped at the FIRST
	// inner fence — truncating the args JSON so every param (and the name, for
	// execute_tool) was silently dropped on large writes. `body` is already
	// bounded per-call by <｜tool▁call▁end｜>, so matching to the LAST ``` is safe
	// and captures the full object, embedded fences included.
	reDSArgs = regexp.MustCompile("(?s)```(?:json)?\\s*(.*)```")
	reDSBlk  = regexp.MustCompile(`(?s)<｜tool▁calls▁begin｜>.*?<｜tool▁calls▁end｜>`)
	reDSOpen = regexp.MustCompile(`(?s)<｜tool▁calls▁begin｜>.*$`)
)

type deepseekTokens struct{}

func (deepseekTokens) Name() string { return "deepseek_tokens" }

func (deepseekTokens) Parse(content string) ([]Call, string, bool) {
	blocks := reDSCall.FindAllStringSubmatch(content, -1)
	if len(blocks) == 0 {
		return nil, content, false
	}
	calls := make([]Call, 0, len(blocks))
	for _, b := range blocks {
		body := b[1]
		nm := reDSName.FindStringSubmatch(body)
		if nm == nil {
			continue
		}
		name := strings.TrimSpace(nm[1])
		if name == "" {
			continue
		}
		args := map[string]any{}
		if a := reDSArgs.FindStringSubmatch(body); a != nil {
			args = objToArgs(strings.TrimSpace(a[1]))
		}
		calls = append(calls, Call{Name: name, Arguments: args})
	}
	if len(calls) == 0 {
		return nil, content, false
	}
	cleaned := reDSBlk.ReplaceAllString(content, "")
	cleaned = reDSOpen.ReplaceAllString(cleaned, "")
	return calls, cleaned, true
}

var (
	reHermes     = regexp.MustCompile(`(?s)<tool_call>\s*(\{.*?\})\s*</tool_call>`)
	reHermesBlk  = regexp.MustCompile(`(?s)<tool_call>.*?</tool_call>`)
	reHermesOpen = regexp.MustCompile(`(?s)<tool_call>.*$`)
)

type hermesTags struct{}

func (hermesTags) Name() string { return "hermes_tags" }

func (hermesTags) Parse(content string) ([]Call, string, bool) {
	matches := reHermes.FindAllStringSubmatch(content, -1)
	if len(matches) == 0 {
		return nil, content, false
	}
	calls := make([]Call, 0, len(matches))
	for _, m := range matches {
		obj, ok := unmarshalObject(m[1])
		if !ok {
			continue
		}
		if c, ok := callFromObject(obj); ok {
			calls = append(calls, c)
		}
	}
	if len(calls) == 0 {
		return nil, content, false
	}
	cleaned := reHermesBlk.ReplaceAllString(content, "")
	cleaned = reHermesOpen.ReplaceAllString(cleaned, "")
	return calls, cleaned, true
}

var reFence = regexp.MustCompile("(?s)```(?:json|tool_call|tool_code)?\\s*(\\{.*?\\}|\\[.*?\\])\\s*```")

type fencedJSON struct{}

func (fencedJSON) Name() string { return "fenced_json" }

func (fencedJSON) Parse(content string) ([]Call, string, bool) {
	candidates := reFence.FindAllStringSubmatch(content, -1)
	var raws []string
	for _, c := range candidates {
		raws = append(raws, c[1])
	}
	if len(raws) == 0 {
		t := strings.TrimSpace(content)
		if strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[") {
			raws = append(raws, t)
		}
	}
	if len(raws) == 0 {
		return nil, content, false
	}
	var calls []Call
	for _, raw := range raws {
		calls = append(calls, jsonToolCalls(raw)...)
	}
	if len(calls) == 0 {
		return nil, content, false
	}
	cleaned := reFence.ReplaceAllString(content, "")
	return calls, cleaned, true
}

// Cursor / Composer-style text tool calls:
//
//	<tool_call>
//	  <function=read>
//	  <parameter=filePath>/tmp/x</parameter>
//	</tool_call>
//
// Loose parameters: value runs until the next '<' (RE2-safe, no lookahead).
var (
	reCursorCall       = regexp.MustCompile(`(?si)<tool_call>(.*?)</tool_call>`)
	reCursorOpen       = regexp.MustCompile(`(?si)<tool_call>(.*)$`)
	reCursorFn         = regexp.MustCompile(`(?i)<function\s*=\s*([A-Za-z0-9_.\-]+)\s*(?:>|(?:<))`)
	reCursorFnAttr     = regexp.MustCompile(`(?i)<function\s+name\s*=\s*"([^"]+)"\s*>`)
	reCursorParam      = regexp.MustCompile(`(?si)<parameter\s*=\s*([A-Za-z0-9_.\-]+)\s*>(.*?)</parameter>`)
	reCursorParamLoose = regexp.MustCompile(`(?si)<parameter\s*=\s*([A-Za-z0-9_.\-]+)\s*>([^<]*)`)
)

type cursorFunctionTags struct{}

func (cursorFunctionTags) Name() string { return "cursor_function_tags" }

func (cursorFunctionTags) Parse(content string) ([]Call, string, bool) {
	type span struct {
		full string
		body string
	}
	var bodies []span
	for _, m := range reCursorCall.FindAllStringSubmatch(content, -1) {
		bodies = append(bodies, span{full: m[0], body: m[1]})
	}
	if len(bodies) == 0 {
		if m := reCursorOpen.FindStringSubmatch(content); m != nil {
			if reCursorFn.MatchString(m[1]) || reCursorFnAttr.MatchString(m[1]) {
				bodies = append(bodies, span{full: m[0], body: m[1]})
			}
		}
	}
	if len(bodies) == 0 {
		if loc := reCursorFn.FindStringIndex(content); loc != nil {
			bodies = append(bodies, span{full: content[loc[0]:], body: content[loc[0]:]})
		} else if loc := reCursorFnAttr.FindStringIndex(content); loc != nil {
			bodies = append(bodies, span{full: content[loc[0]:], body: content[loc[0]:]})
		} else {
			return nil, content, false
		}
	}

	calls := make([]Call, 0, len(bodies))
	cleaned := content
	for _, b := range bodies {
		name := ""
		if m := reCursorFn.FindStringSubmatch(b.body); m != nil {
			name = strings.TrimSpace(m[1])
		} else if m := reCursorFnAttr.FindStringSubmatch(b.body); m != nil {
			name = strings.TrimSpace(m[1])
		}
		if name == "" {
			continue
		}
		args := map[string]any{}
		params := reCursorParam.FindAllStringSubmatch(b.body, -1)
		if len(params) == 0 {
			params = reCursorParamLoose.FindAllStringSubmatch(b.body, -1)
		}
		for _, p := range params {
			key := strings.TrimSpace(p[1])
			if key == "" {
				continue
			}
			args[key] = coerceValue(p[2])
		}
		calls = append(calls, Call{Name: name, Arguments: args})
		cleaned = strings.Replace(cleaned, b.full, "", 1)
	}
	if len(calls) == 0 {
		return nil, content, false
	}
	return calls, strings.TrimSpace(cleaned), true
}
