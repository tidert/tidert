package middlewareplugin

import "github.com/tidert/tidert/runtime/internal/domain/ports"

const (
	ToolBefore = "before"
	ToolAfter  = "after"
)

type Message struct {
	Role       string `json:"role"`
	Content    string `json:"content"`
	ToolCallID string `json:"tool_call_id,omitempty"`
	Name       string `json:"name,omitempty"`
}

type ToolCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type Context struct {
	AgentID      string         `json:"agent_id"`
	SessionID    string         `json:"session_id"`
	UserID       string         `json:"user_id"`
	Turn         int            `json:"turn"`
	SystemPrompt string         `json:"system_prompt"`
	Messages     []Message      `json:"messages"`
	Metadata     map[string]any `json:"metadata,omitempty"`
}

type BeforeRequest struct {
	Context Context `json:"context"`
}

type BeforeResult struct {
	SystemPrompt string    `json:"system_prompt"`
	Messages     []Message `json:"messages"`
	Response     string    `json:"response,omitempty"`
	ShortCircuit bool      `json:"short_circuit,omitempty"`
}

type AfterRequest struct {
	Context   Context    `json:"context"`
	Response  string     `json:"response"`
	ToolCalls []ToolCall `json:"tool_calls,omitempty"`
}

type AfterResult struct {
	Response string `json:"response"`
}

func contextFromPorts(m *ports.MiddlewareContext) Context {
	return Context{
		AgentID: m.AgentID, SessionID: m.SessionID, UserID: m.UserID,
		Turn: m.Turn, SystemPrompt: m.SystemPrompt,
		Messages: messagesFromPorts(m.Messages), Metadata: m.Metadata,
	}
}

func messagesFromPorts(in []ports.LLMMessage) []Message {
	out := make([]Message, len(in))
	for i := range in {
		out[i] = Message{Role: in[i].Role, Content: in[i].Content, ToolCallID: in[i].ToolCallID, Name: in[i].Name}
	}
	return out
}

func messagesToPorts(in []Message) []ports.LLMMessage {
	out := make([]ports.LLMMessage, len(in))
	for i := range in {
		out[i] = ports.LLMMessage{Role: in[i].Role, Content: in[i].Content, ToolCallID: in[i].ToolCallID, Name: in[i].Name}
	}
	return out
}

func toolCallsFromPorts(in []ports.LLMToolCall) []ToolCall {
	if len(in) == 0 {
		return nil
	}
	out := make([]ToolCall, len(in))
	for i := range in {
		out[i] = ToolCall{ID: in[i].ID, Name: in[i].Name, Arguments: in[i].Arguments}
	}
	return out
}
