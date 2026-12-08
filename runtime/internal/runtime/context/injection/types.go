package injection

import (
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

type Mode string

const (
	ModeDirect        Mode = "direct"
	ModeCompactDirect Mode = "compact_direct"
	ModeDiscovery     Mode = "discovery"
	ModeFocused       Mode = "focused"
)

var AllModes = []Mode{ModeDirect, ModeCompactDirect, ModeDiscovery, ModeFocused}

type Decision struct {
	Mode           Mode
	Tools          []llm.ToolSpec
	Candidates     []Candidate
	ContextWindow  int
	Budget         int
	ToolTokens     int
	CompactTokens  int
	OverrideUsed   bool
	OverrideReason string
}

const (
	MaxContextRatio = 0.20

	DefaultContextWindow = 8000
)

func resolveContextWindow(agent *schema.Agent, runtime *schema.RuntimeBlock) int {
	if agent != nil && agent.Brain.Context != nil && agent.Brain.Context.MaxTokens > 0 {
		return agent.Brain.Context.MaxTokens
	}
	if runtime != nil && runtime.Context != nil && runtime.Context.MaxTokens > 0 {
		return runtime.Context.MaxTokens
	}
	return DefaultContextWindow
}

func resolveModeOverride(rt *schema.RuntimeBlock) (Mode, bool) {
	if rt == nil || rt.ToolInjection == "" {
		return "", false
	}
	switch rt.ToolInjection {
	case schema.ToolInjectionDirect:
		return ModeDirect, true
	case schema.ToolInjectionCompactDirect:
		return ModeCompactDirect, true
	case schema.ToolInjectionDiscovery:
		return ModeDiscovery, true
	case schema.ToolInjectionFocused:
		return ModeFocused, true
	}
	return "", false
}
