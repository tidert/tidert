package hooks

import "github.com/tidert/tidert/runtime/internal/application/compiler/schema"

type Payload struct {
	Event     schema.HookEvent
	AppID     string
	SessionID string
	UserID    string
	TurnID    string
	AgentID   string

	ToolName   string
	ToolArgs   map[string]any
	ToolStatus string
	ToolError  string
	ToolResult map[string]any

	LLMContent  string
	UserMessage string

	TurnCount     int
	MessageCount  int
	ToolCallsUsed int

	TokensUsed int
	MaxTokens  int

	OpenTasks    int
	TasksSummary string

	ErrorType string
}

func (p Payload) cloneForAsync() Payload {
	if p.ToolArgs != nil {
		m := make(map[string]any, len(p.ToolArgs))
		for k, v := range p.ToolArgs {
			m[k] = v
		}
		p.ToolArgs = m
	}
	if p.ToolResult != nil {
		m := make(map[string]any, len(p.ToolResult))
		for k, v := range p.ToolResult {
			m[k] = v
		}
		p.ToolResult = m
	}
	return p
}
