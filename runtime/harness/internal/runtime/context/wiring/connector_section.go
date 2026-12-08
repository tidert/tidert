package wiring

import (
	"hash/fnv"
	"sort"
	"strconv"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/application/policy"
	domainmodule "github.com/fluxrt/fluxrt/runtime/internal/domain/module"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/connector"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

// connectorModuleID is the single module id every Hub connector tool lives under.
const connectorModuleID = connector.ModuleID

const connectorSectionTitle = "Connectors (connected — use directly)"

// connectorSection builds the per-turn system-prompt section that makes the
// agent aware of the connectors it can use right now. The actions are already
// gated by the Hub (associated∩connected) and injected as callable tools, so
// this only names and groups them by connector — enough for the model to reach
// for them instead of claiming it has no access. Generic over every connector:
// no per-connector text lives here.
func connectorSection(actions []policy.AvailableAction) *domainmodule.PromptSection {
	if len(actions) == 0 {
		return nil
	}
	examples := map[string][]string{}
	var order []string
	for _, a := range actions {
		conn, act := splitConnectorAction(a.Action)
		if conn == "" {
			continue
		}
		if _, seen := examples[conn]; !seen {
			order = append(order, conn)
		}
		if act != "" && len(examples[conn]) < 6 {
			examples[conn] = append(examples[conn], act)
		}
	}
	if len(order) == 0 {
		return nil
	}
	sort.Strings(order)

	var b strings.Builder
	b.WriteString("These connectors are connected and ready for this user in this app. Their tools are already available to you — call them directly. You DO have access to these services; never say you cannot reach them, and never ask the user for an API key, token, or password.\n")
	for _, conn := range order {
		b.WriteString("\n- ")
		b.WriteString(conn)
		if acts := examples[conn]; len(acts) > 0 {
			b.WriteString(": ")
			b.WriteString(strings.Join(acts, ", "))
		}
	}
	b.WriteString("\n\nTo add a connector that is not listed, tell the user to connect it in Settings → Connectors; it becomes usable here automatically once connected. Do not invent connector or tool names.")
	return &domainmodule.PromptSection{Title: connectorSectionTitle, Content: b.String(), Priority: 60}
}

// splitConnectorAction turns a Hub action like "gmail.search_messages" into its
// connector ("gmail") and action ("search_messages"). An action without a dot
// falls back to the whole string as the connector name.
func splitConnectorAction(action string) (conn, act string) {
	if i := strings.IndexByte(action, '.'); i >= 0 {
		return action[:i], action[i+1:]
	}
	return action, ""
}

// mergeConnectorSpecs appends the Hub connector actions to the base toolset as
// callable LLM tool specs. The wire name is dotless and valid; Canonical carries
// the true FQN (connector.<connector>.<action>) so the engine maps a tool call
// straight back to it (engine's explicit alias map), and the schema is carried
// through so the model is offered real parameters. De-duplicated by wire name.
func mergeConnectorSpecs(base []llm.ToolSpec, actions []policy.AvailableAction) []llm.ToolSpec {
	if len(actions) == 0 {
		return base
	}
	out := make([]llm.ToolSpec, len(base), len(base)+len(actions))
	copy(out, base)
	seen := make(map[string]struct{}, len(out))
	for _, t := range out {
		seen[t.Name] = struct{}{}
	}
	for _, a := range actions {
		if a.Spec == nil {
			continue
		}
		wire := connectorWireName(a.Spec.Name)
		if _, dup := seen[wire]; dup {
			continue
		}
		seen[wire] = struct{}{}
		params, _ := a.Spec.ToJSONSchema()["parameters"].(map[string]any)
		out = append(out, llm.ToolSpec{
			Name:        wire,
			Description: a.Spec.Description,
			Parameters:  params,
			Canonical:   a.Spec.Name,
		})
	}
	return out
}

// connectorWireName encodes a connector FQN into a valid, dotless LLM tool name.
// It replaces dots with underscores and, if the result would exceed the 64-char
// tool-name limit, keeps a prefix plus a stable hash suffix so it stays unique.
func connectorWireName(fqn string) string {
	w := strings.ReplaceAll(fqn, ".", "_")
	if len(w) <= 64 {
		return w
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(fqn))
	return w[:55] + "_" + strconv.FormatUint(uint64(h.Sum32()), 16)
}
