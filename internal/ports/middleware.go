package ports

import "context"

type MiddlewareContext struct {
	AgentID      string
	SessionID    string
	UserID       string
	Turn         int
	SystemPrompt string
	Messages     []LLMMessage
	Metadata     map[string]any
}

type AppMiddleware interface {
	Name() string
	Before(ctx context.Context, mctx *MiddlewareContext) (response string, shortCircuit bool, err error)
	After(ctx context.Context, mctx *MiddlewareContext, response string, toolCalls []LLMToolCall) (string, error)
}
