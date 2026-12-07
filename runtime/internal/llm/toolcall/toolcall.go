package toolcall

import "strings"

type Call struct {
	Name      string
	Arguments map[string]any
}

type Result struct {
	Calls   []Call
	Cleaned string
	Format  string
}

func (r Result) Matched() bool { return r.Format != "" && len(r.Calls) > 0 }

type Parser interface {
	Name() string
	Parse(content string) (calls []Call, cleaned string, ok bool)
}

type Registry struct {
	parsers []Parser
}

func New(parsers ...Parser) *Registry {
	return &Registry{parsers: append([]Parser(nil), parsers...)}
}

func (r *Registry) Register(p Parser) {
	if p != nil {
		r.parsers = append(r.parsers, p)
	}
}

func (r *Registry) Extract(content string) Result {
	if content == "" || !mightContainCall(content) {
		return Result{Cleaned: content}
	}
	for _, p := range r.parsers {
		if calls, cleaned, ok := p.Parse(content); ok && len(calls) > 0 {
			return Result{Calls: calls, Cleaned: strings.TrimSpace(cleaned), Format: p.Name()}
		}
	}
	return Result{Cleaned: content}
}

func mightContainCall(s string) bool {
	for _, marker := range []string{
		"<invoke",
		"<function_calls",
		"<tool_call",
		"<toolcall",
		"<tool ",
		"<function",
		"<function=",
		"tool▁call",
		"tool_call",
		"tool_use",
		"function_call",
		"tool_name",
		"```",
		"Action:",
		"Action Input:",
		"Arguments:",
		"✿FUNCTION✿",
		"<|python_tag|>",
		"[TOOL_CALLS]",
		"[tool_calls]",
		"[Called tools:",
		"execute:",
		"args:",
		">{",
		"<minimax:tool_call",
	} {
		if strings.Contains(s, marker) {
			return true
		}
	}
	// Pythonic / bare JSON / tag-named forms.
	if strings.Contains(s, "{") || strings.Contains(s, "[") {
		return true
	}
	if strings.Contains(s, "(") && (strings.Contains(s, ".") || strings.Contains(s, "_")) {
		return true
	}
	// CamelCase XML tool tags: <fileRead>...
	if strings.Contains(s, "<") && strings.Contains(s, ">") {
		return true
	}
	return false
}

// Default tries specific textual formats first; pythonic last (most ambiguous).
var Default = New(
	anthropicXML{},
	deepseekTokens{},
	kimiTokens{},
	cursorFunctionTags{},
	hermesTags{},
	toolcallTagJSON{},
	namedToolXML{},
	qwenSpecial{},
	llamaPythonTag{},
	bracketToolCalls{},
	calledToolsLog{},
	reactAction{},
	glmExecute{},
	tagNamedJSON{},
	fencedJSON{},
	pythonicCalls{},
)

func Extract(content string) Result { return Default.Extract(content) }
