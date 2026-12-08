package runtime

import (
	"context"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
)

type ToolDispatcher interface {
	Dispatch(ctx context.Context, call ToolInvocation) ToolOutcome
}

type ToolInvocation struct {
	CallID    string
	Name      string
	Args      map[string]any
	AppID     string
	AgentID   string
	UserID    string
	SessionID string

	AgentRunID string

	UserJWT string
}

type ToolOutcome struct {
	Status     string
	Parts      []sessionstore.MessagePart
	Error      string
	DurationMs int64
	Diff       *tool.DiffView
	Metadata   map[string]any
}

type NoopDispatcher struct{}

func (NoopDispatcher) Dispatch(_ context.Context, call ToolInvocation) ToolOutcome {
	return ToolOutcome{
		Status: "errored",
		Error:  "tool dispatcher not wired (tool=" + call.Name + ")",
	}
}

type StaticToolDispatcher struct {
	Outcomes map[string]ToolOutcome
}

func (s *StaticToolDispatcher) Dispatch(_ context.Context, call ToolInvocation) ToolOutcome {
	if s.Outcomes == nil {
		return ToolOutcome{Status: "errored", Error: "no outcome configured for " + call.Name}
	}
	out, ok := s.Outcomes[call.Name]
	if !ok {
		return ToolOutcome{Status: "errored", Error: "no outcome configured for " + call.Name}
	}
	return out
}
