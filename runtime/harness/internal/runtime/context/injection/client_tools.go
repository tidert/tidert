package injection

import (
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/toolname"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

// ClientToolSpecs turns ui.client_tools into tools the agent calls; the app's
// web interface runs them (or, with display, just renders their arguments).
func ClientToolSpecs(defs []schema.ClientTool) []llm.ToolSpec {
	specs := make([]llm.ToolSpec, 0, len(defs))
	for _, d := range defs {
		params := d.Parameters
		if params == nil {
			params = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		desc := strings.TrimSpace(d.Description)
		if d.Display {
			desc += " Shown in the user's interface as soon as you call it; returns at once."
		} else {
			desc += " Runs in the user's interface and returns its result."
		}
		specs = append(specs, llm.ToolSpec{
			Name:        sanitizeToolName(toolname.ClientToolPrefix + d.Name),
			Description: desc,
			Parameters:  params,
		})
	}
	return specs
}
