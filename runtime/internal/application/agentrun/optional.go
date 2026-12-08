package agentrun

import (
	"context"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

// Optional capabilities of a harness. The host checks for them with a type assertion on
// the Runner and degrades when a harness does not offer one.

type ToolExecutor interface {
	ExecuteToolGated(ctx context.Context, inv ToolInvocation) ToolOutcome
}

type VoiceContextProvider interface {
	VoiceContextFor(ctx context.Context, appID, agentID, userID, sessionID string) (systemPrompt string, tools []llm.ToolSpec, err error)
}

type SessionPrewarmer interface {
	PreWarmSession(sessionID, appID string)
}

type BusinessVarExpander interface {
	ExpandBusinessVars(sessionID, text string) string
}

type ToolSurfaceDebugger interface {
	VoiceContextProvider
	ToolIndexFQNs(ctx context.Context, appID, agentID string) []string
	ContextCacheDebug() []string
}

// RealtimeToolHost is what realtime voice needs: the agent's context and a gated tool call.
type RealtimeToolHost interface {
	VoiceContextProvider
	ToolExecutor
}
