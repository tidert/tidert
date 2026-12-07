package toolcall

import (
	"regexp"
	"strings"
)

// Kimi (K2) writes its native tool-call tokens as plain text when the call is
// not parsed upstream (e.g. a tool missing from the request):
//
//	<|tool_calls_section_begin|><|tool_call_begin|>functions.ask_user:0
//	<|tool_call_argument_begin|>{"question": "…"}<|tool_call_end|><|tool_calls_section_end|>
var (
	reKimiCall = regexp.MustCompile(`(?s)<\|tool_call_begin\|>\s*([^<]*?)\s*<\|tool_call_argument_begin\|>(.*?)<\|tool_call_end\|>`)
	reKimiBlk  = regexp.MustCompile(`(?s)<\|tool_calls_section_begin\|>.*?<\|tool_calls_section_end\|>`)
	reKimiOpen = regexp.MustCompile(`(?s)<\|tool_calls_section_begin\|>.*$`)
)

type kimiTokens struct{}

func (kimiTokens) Name() string { return "kimi_tokens" }

func (kimiTokens) Parse(content string) ([]Call, string, bool) {
	if !strings.Contains(content, "<|tool_call_begin|>") {
		return nil, content, false
	}
	var calls []Call
	for _, m := range reKimiCall.FindAllStringSubmatch(content, -1) {
		name := kimiToolName(m[1])
		if name == "" {
			continue
		}
		args := map[string]any{}
		if raw := strings.TrimSpace(m[2]); raw != "" {
			args = objToArgs(raw)
		}
		calls = append(calls, Call{Name: name, Arguments: args})
	}
	if len(calls) == 0 {
		return nil, content, false
	}
	cleaned := reKimiBlk.ReplaceAllString(content, "")
	cleaned = reKimiOpen.ReplaceAllString(cleaned, "")
	return calls, strings.TrimSpace(cleaned), true
}

// "functions.ask_user:0" → "ask_user"; "functions.context_builder__ask_user:1"
// → "context_builder__ask_user".
func kimiToolName(raw string) string {
	name := strings.TrimSpace(raw)
	name = strings.TrimPrefix(name, "functions.")
	if i := strings.LastIndex(name, ":"); i > 0 {
		name = name[:i]
	}
	return strings.TrimSpace(name)
}
