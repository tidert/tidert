package runtime

import (
	"github.com/tidert/tidert/runtime/pkg/harness/llm"
	"github.com/tidert/tidert/runtime/pkg/harness/schema"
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
