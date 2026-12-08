package runtime

import (
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

type ToolCatalog interface {
	ToolsForAgent(agent *schema.Agent) []llm.ToolSpec
}

type NoToolsCatalog struct{}

func (NoToolsCatalog) ToolsForAgent(_ *schema.Agent) []llm.ToolSpec {
	return nil
}

type StaticToolCatalog struct {
	Tools []llm.ToolSpec
}

func (c *StaticToolCatalog) ToolsForAgent(_ *schema.Agent) []llm.ToolSpec {
	if len(c.Tools) == 0 {
		return nil
	}
	out := make([]llm.ToolSpec, len(c.Tools))
	copy(out, c.Tools)
	return out
}
