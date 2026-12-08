package runtime

import (
	"context"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime/context/injection"
	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime/context/prompt"
	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

type ContextBuilder interface {
	BuildFor(ctx context.Context, in ContextRequest) (ContextResult, error)
}

type ContextRequest struct {
	App   *appmgr.RuntimeApp
	Agent *schema.Agent

	AppName    string
	AppVersion string
	UserID     string

	Focus injection.FocusRequest

	MemoryEnabled bool

	AgentEnabled bool

	CallAppEnabled  bool
	AskUserEnabled  bool
	UseSkillEnabled bool
	AgentMsgEnabled bool
	// RequestConnectionEnabled: the app grants context_builder.request_connection
	// by name (agents that build other agents).
	RequestConnectionEnabled bool
	RequestSecretEnabled     bool

	Memory *prompt.WorkingMemoryView

	// ConnectorApps are extra app ids whose associated connector tools are merged
	// after the session app's own (a channel member session gets its channel's).
	ConnectorApps []string

	ExtraModules []string
}

type ContextResult struct {
	Tools        []llm.ToolSpec
	SystemPrompt string
	Mode         string

	Reachable    []llm.ToolSpec
	UnknownFocus []string
}
