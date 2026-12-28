package runtime

import (
	"encoding/json"
	"strings"

	"github.com/tidert/tidert/runtime/pkg/harness/llm"
	"github.com/tidert/tidert/runtime/pkg/harness/sessionstore"
	"github.com/tidert/tidert/runtime/pkg/harness/toolname"
)

// maxPromotedPerTurn bounds how many found tools one turn adds to the offered list, so a turn of searches cannot grow
// the prompt without end.
const maxPromotedPerTurn = 8

// promoteFound offers directly, from the next round on, the reachable tools the agent found or ran indirectly in this
// round: a search_tools or get_tool hit, an execute_tool target. Called directly, a tool gets its parameters as the
// JSON object the model writes natively; through execute_tool it gets them as a string the model must escape, and
// large ones broke (four automations in production arrived with a brace too many or too few, and the agent
// retried them in the same turn). promoted counts the tools this turn already added.
func promoteFound(tools, reachable []llm.ToolSpec, calls []llm.ChatToolCall, outcomes []ToolOutcome, promoted int) ([]llm.ToolSpec, int) {
	if len(reachable) == 0 || promoted >= maxPromotedPerTurn {
		return tools, promoted
	}
	for i, call := range calls {
		var names []string
		switch call.Name {
		case "context_builder.execute_tool":
			if n, ok := call.Arguments["name"].(string); ok {
				names = append(names, n)
			}
		case "context_builder.search_tools", "context_builder.get_tool":
			if i < len(outcomes) {
				names = append(names, foundNames(outcomes[i].Parts)...)
			}
		}
		for _, n := range names {
			if promoted >= maxPromotedPerTurn {
				return tools, promoted
			}
			if offers(tools, n) {
				continue
			}
			for _, s := range reachable {
				if specNamed(s, n) {
					tools = append(tools, s)
					promoted++
					break
				}
			}
		}
	}
	return tools, promoted
}

// foundNames reads the tool names a search_tools (« hits ») or get_tool (« name ») result gives.
func foundNames(parts []sessionstore.MessagePart) []string {
	var names []string
	for _, p := range parts {
		if p.Type != sessionstore.PartTypeText || p.Text == "" {
			continue
		}
		var out struct {
			Name string `json:"name"`
			Hits []struct {
				Name string `json:"name"`
			} `json:"hits"`
		}
		if json.Unmarshal([]byte(p.Text), &out) != nil {
			continue
		}
		if out.Name != "" {
			names = append(names, out.Name)
		}
		for _, h := range out.Hits {
			if h.Name != "" {
				names = append(names, h.Name)
			}
		}
	}
	return names
}

func offers(tools []llm.ToolSpec, name string) bool {
	for _, s := range tools {
		if specNamed(s, name) {
			return true
		}
	}
	return false
}

func specNamed(s llm.ToolSpec, name string) bool {
	fqn := toolname.Canonicalize(name)
	return s.Name == name || s.Canonical == fqn || toolname.Canonicalize(s.Name) == fqn
}

// unprefixBuiltinTools gives back its name to a built-in tool of the context builder the model wrote under a server's
// prefix (« mcp_shop_search_tools », « mcp_shop_use_skill »). A tool of that name the server really has keeps the call,
// offered or not.
func unprefixBuiltinTools(calls []llm.ChatToolCall, offered, reachable []llm.ToolSpec) {
	const builtin = "context_builder."
	for i, call := range calls {
		for _, s := range offered {
			meta := s.Canonical
			if meta == "" {
				meta = toolname.Canonicalize(s.Name)
			}
			action, ok := strings.CutPrefix(meta, builtin)
			if !ok || action == "" {
				continue
			}
			prefix, ok := strings.CutSuffix(call.Name, action)
			module := strings.TrimRight(prefix, "_.")
			if !ok || module == "" || module == prefix {
				continue
			}
			own := module + "." + action
			if own != meta && !offers(offered, own) && !offers(reachable, own) &&
				(hasModule(offered, module) || hasModule(reachable, module)) {
				calls[i].Name = meta
				break
			}
		}
	}
}

func hasModule(tools []llm.ToolSpec, module string) bool {
	for _, s := range tools {
		name := s.Canonical
		if name == "" {
			name = toolname.Canonicalize(s.Name)
		}
		if strings.HasPrefix(name, module+".") {
			return true
		}
	}
	return false
}
