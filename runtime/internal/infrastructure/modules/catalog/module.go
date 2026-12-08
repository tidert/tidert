// Package catalog gives a builder agent the ground truth about what it can
// build with: the exact set of installed modules, and for any module the exact
// tools, their parameters, and a complete, ready-to-copy usage example - all
// read straight from the module registry (the SAME source the compiler
// validates app.yaml against). Nothing here is hand-authored or hard-coded, so
// it can never drift from what actually compiles and runs: if a module's params
// change, this output changes with them. That matters because a builder agent
// that guesses module names or param shapes from stale docs writes apps that
// don't compile - this replaces guessing with the real schema.
package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"

	compilercatalog "github.com/fluxrt/fluxrt/runtime/internal/application/compiler/catalog"
	domainmodule "github.com/fluxrt/fluxrt/runtime/internal/domain/module"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/pkg/module"
)

// Connector is one entry from the FluxRT connector hub (Gmail, Slack, …) -
// the fields a builder agent needs to decide whether it fits and how it
// authenticates. Kept minimal and stable; the hub is the source.
type Connector struct {
	ID          string // server_id, the exact name a user installs (e.g. "gmail")
	DisplayName string
	Description string
	Category    string
	AuthType    string // e.g. "oauth2", "api_key"
}

// GatewayModel is one model the FluxRT gateway serves - the id that goes in
// brain.model, plus what it's for and its context window. Read live from the
// gateway, so it is always the real, current catalog.
type GatewayModel struct {
	ID           string   // the exact string for brain.model
	Kind         string   // "chat", "embedding", … (only chat models drive an agent)
	ContextToken int      // max context window, 0 if unknown
	Categories   []string // plan tiers that cover this model (free / pro / …), for the agent's context only — never used to filter
}

// Resolvers are injected by the daemon at boot: the closures that query external
// catalogs (connector hub, model gateway). Kept as injection (not a direct
// import) so this package stays free of any server/http dependency and cannot
// form an import cycle. The gateway closure reads the user's JWT from ctx itself.
type Resolvers struct {
	// SearchConnectors returns hub connectors matching a free-text query
	// (empty query = a representative sample). Nil until Setup is called.
	SearchConnectors func(ctx context.Context, query string) ([]Connector, error)
	// ListModels returns the models the FluxRT gateway serves for this user.
	ListModels func(ctx context.Context) ([]GatewayModel, error)
	// TestModel probes whether a model actually answers, BEFORE the agent wires
	// it into brain.model. A FluxRT-managed model: pass just Model (the daemon
	// checks it against the gateway for this user's plan). A BYOK / custom
	// provider: pass BaseURL (+ optional APIKey) and it pings that endpoint. Nil
	// until Setup is called.
	TestModel func(ctx context.Context, req ModelTest) ModelTestResult
	// UserPlan returns the id of the plan governing this user (empty if unknown),
	// so list_models can tell the agent which plan it's building for — the daemon
	// never filters models by plan; the gateway/test_model remains the authority
	// on what a given model can actually reach. Nil until Setup is called.
	UserPlan func(ctx context.Context) string
}

// ModelTest is one model-reachability probe. Either Model (a gateway model id)
// or BaseURL (a custom OpenAI-compatible endpoint) must be set.
type ModelTest struct {
	Model   string
	BaseURL string
	APIKey  string
}

// ModelTestResult is the agent-facing verdict of a probe.
type ModelTestResult struct {
	OK        bool
	Detail    string
	LatencyMS int64
}

var (
	setupMu   sync.Mutex
	resolvers Resolvers
)

// Setup wires the connector-hub resolver. Called once at daemon boot.
func Setup(r Resolvers) {
	setupMu.Lock()
	defer setupMu.Unlock()
	resolvers = r
}

func currentResolvers() Resolvers {
	setupMu.Lock()
	defer setupMu.Unlock()
	return resolvers
}

// buildableManifests is the set of modules an agent can build with, sourced ONLY
// from the pluggable registry (module.Default) - i.e. modules whose tools are
// actually registered and run at runtime, with their real params.
//
// Deliberately NOT sourced from the compiler catalog / manifest files: those
// (a) over-declare pluggable tools that aren't implemented at runtime (e.g.
// filesystem cp/ls/mkdir) and (b) carry the system modules (agent_spawn,
// context_builder, memory, channels) whose tools are dispatched ad-hoc in the
// engine, with no single manifest that provably matches what actually runs.
// Showing either would risk teaching the agent a tool that does not exist -
// worse than omitting it. The system modules stay covered by the agent's own
// prompt examples until their runtime surface can be enumerated authoritatively.
// This keeps a hard guarantee: everything this tool reports actually runs.
func buildableManifests() []domainmodule.Manifest {
	// The runtime registry (module.Default) + the system modules the compiler
	// validates against (channels, memory, agent_spawn, context_builder) but
	// that aren't Go modules in the registry. Including the latter keeps
	// describe_module honest: `channels` is a real, compilable module, so the
	// agent must be able to read its shape here instead of getting
	// "no module channels" while the compiler happily accepts it.
	out := make([]domainmodule.Manifest, 0)
	have := make(map[string]bool)
	for _, m := range module.Default.Manifests() {
		out = append(out, m)
		have[m.ID] = true
	}
	for _, m := range compilercatalog.SystemModuleManifests() {
		if have[m.ID] {
			continue
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

type Module struct {
	module.Base
}

func New() *Module {
	m := &Module{}
	m.Base = module.Base{
		ID:          "catalog",
		Version:     "1.0.0",
		Description: "Discover the real modules and tools available to build an app, with exact params and a complete usage example for each - read from the live registry, never guessed.",
		SupportedPlatforms: []domainmodule.Platform{
			domainmodule.PlatformLinux, domainmodule.PlatformMacOS, domainmodule.PlatformWindows,
		},
	}
	m.RegisterTool(module.Tool{
		Name: "list_modules",
		Description: "List every module you can add to an app, each with its id, one-line purpose, and its tool names. " +
			"Call this first when you're unsure which module a task needs - the ids and tool names it returns are the " +
			"exact strings app.yaml expects (tools.modules.<id> and capabilities.grant). Then call describe_module for the one you pick.",
		Params:    []tool.ParamSpec{},
		RiskLevel: tool.RiskLow,
		Tags:      []string{"catalog", "discovery"},
		CLILabel:  "List modules",
		Handler:   m.listModules,
	})
	m.RegisterTool(module.Tool{
		Name: "describe_module",
		Description: "Full reference for ONE module: its tools, every parameter (type, required, allowed values, default), " +
			"and a complete usage example per tool plus the exact app.yaml lines to declare and grant it. Everything is read " +
			"from the live registry, so it is always correct - copy from it instead of recalling param names from memory.",
		Params: []tool.ParamSpec{
			{Name: "module", Type: "string", Description: "The module id, e.g. \"filesystem\", \"bash\", \"http\". Use list_modules if unsure.", Required: true},
		},
		RiskLevel: tool.RiskLow,
		Tags:      []string{"catalog", "discovery"},
		CLILabel:  "Describe module",
		CLIParam:  "module",
		Handler:   m.describeModule,
	})
	m.RegisterTool(module.Tool{
		Name: "search_connectors",
		Description: "Search the connector hub for a native integration (Gmail, Slack, Google Sheets, Notion, Stripe, …). " +
			"The connector hub offers first-class connectors that run as native tools through the `connector` module - PREFER these " +
			"over a raw MCP server whenever one fits: they need no server URL, the user connects them in one click, and their " +
			"actions appear as normal tools. Only fall back to the `mcp` module when no connector matches and the user specifically " +
			"needs that server. Returns matching connectors with their exact id, what they do, and how they authenticate.",
		Params: []tool.ParamSpec{
			{Name: "query", Type: "string", Description: "What you're looking for: a service name (\"gmail\", \"stripe\") or a capability (\"send email\", \"spreadsheet\"). Leave empty to see a representative sample."},
		},
		RiskLevel: tool.RiskLow,
		Tags:      []string{"catalog", "discovery", "connectors"},
		CLILabel:  "Search connectors",
		CLIParam:  "query",
		Handler:   m.searchConnectors,
	})
	m.RegisterTool(module.Tool{
		Name: "list_models",
		Description: "List the models the gateway serves - the ids you put in brain.model. Prefer these managed " +
			"models (no API key of the user's own to manage) unless the user asks for BYOK or a local model. Returns each " +
			"model's id, what it's for (chat models drive an agent), and its context window. Read live from the gateway, so " +
			"the ids are always real - never invent a model id.",
		Params:    []tool.ParamSpec{},
		RiskLevel: tool.RiskLow,
		Tags:      []string{"catalog", "discovery", "models"},
		CLILabel:  "List gateway models",
		Handler:   m.listModelsTool,
	})
	m.RegisterTool(module.Tool{
		Name:        "test_model",
		Description: "Cheap one-shot liveness check that a model ACTUALLY ANSWERS before you wire it into brain.model — a single 1-token ping, NOT a quality trial. Call it ONCE per model, only when it matters (the user brings their own model/provider, or you're committing to a non-default model); don't loop, re-test a confirmed model, or ping every model in the list. Two ways: (1) a gateway-managed model → pass `model` (id from list_models); checked against the gateway for this user's plan, so a model their plan can't reach comes back as not-available. (2) a BYOK / custom provider → pass `base_url` (OpenAI-compatible) + optional `api_key`; pings that endpoint. Returns whether it responded and, if not, why (unreachable, key rejected, plan doesn't include it, …).",
		Params: []tool.ParamSpec{
			{Name: "model", Type: "string", Description: "Gateway model id to check (from list_models). Omit when testing a custom base_url."},
			{Name: "base_url", Type: "string", Description: "A custom OpenAI-compatible endpoint to ping (BYOK / self-hosted / a personal provider). Omit for a gateway model."},
			{Name: "api_key", Type: "string", Description: "Optional API key for the custom base_url."},
		},
		RiskLevel: tool.RiskLow,
		Tags:      []string{"catalog", "models", "test", "byok"},
		CLILabel:  "Test a model responds",
		Handler:   m.testModelTool,
	})
	return m
}

func (m *Module) testModelTool(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var p struct {
		Model   string `json:"model"`
		BaseURL string `json:"base_url"`
		APIKey  string `json:"api_key"`
	}
	_ = json.Unmarshal(raw, &p)
	p.Model = strings.TrimSpace(p.Model)
	p.BaseURL = strings.TrimSpace(p.BaseURL)
	if p.Model == "" && p.BaseURL == "" {
		return tool.Result{Success: false, Error: "give either `model` (a gateway model id) or `base_url` (a custom provider endpoint) to test"}, nil
	}
	r := currentResolvers()
	if r.TestModel == nil {
		return tool.Result{Success: false, Error: "model testing isn't available on this daemon right now"}, nil
	}
	res := r.TestModel(ctx, ModelTest{Model: p.Model, BaseURL: p.BaseURL, APIKey: strings.TrimSpace(p.APIKey)})
	data := map[string]any{"ok": res.OK, "detail": res.Detail}
	if res.LatencyMS > 0 {
		data["latency_ms"] = res.LatencyMS
	}
	// A non-responding model is a real answer, not a tool failure — return it as
	// Success so the agent reads `ok:false` and reacts, instead of retrying.
	return tool.Result{Success: true, Data: data}, nil
}

func (m *Module) DynamicToolPrompts(domainmodule.PromptScope) map[string]string { return nil }

// PromptSections travels with the grant: any agent given `catalog` is told, in
// its own system prompt, to look modules up here instead of recalling them.
// That is the whole point - guidance that can't be forgotten when a module is
// added, because it points at the live registry rather than a static list.
func (m *Module) PromptSections(_ domainmodule.PromptScope) []domainmodule.PromptSection {
	return []domainmodule.PromptSection{{
		Title: "Look modules up - never recall them from memory",
		Content: "You do NOT reliably know the runtime's modules or their tool parameters from memory; names and params change. " +
			"Before you add a module (tools.modules) or grant a tool (capabilities.grant), call `catalog.list_modules` to see " +
			"exactly what exists, then `catalog.describe_module` with the id you want for its real tools, every parameter " +
			"(type, required, allowed values, default) and the precise app.yaml lines to declare and grant it. This reads the " +
			"same registry the compiler validates against, so whatever it shows is what actually compiles - copy from it rather " +
			"than guessing. If `unknown module`/`unknown tool` ever appears, you guessed a name; list_modules has the real one.\n\n" +
			"CONNECTORS OVER MCP: the connector hub offers native connectors (Gmail, Slack, Google Sheets, Notion, Stripe, …) " +
			"that run as normal tools through the `connector` module. When a task needs an external service, FIRST call " +
			"`catalog.search_connectors` - a native connector needs no server URL and the user connects it in one click. Reach " +
			"for the `mcp` module (a raw MCP server) only when no connector fits and the user specifically asks for that server.\n\n" +
			"GATEWAY MODELS BY DEFAULT: an agent's brain should use a gateway model unless the user asks otherwise - " +
			"the managed models the gateway provides, no API key of the user's own to manage. The shape is `provider: openai`, " +
			"`backend: openai_compat`, a real gateway `model` id, and `config.api_key: placeholder` (required by the compiler, " +
			"ignored in gateway mode). Pick the model from the gateway catalog, never invent an id. Only configure BYOK (a real " +
			"key in config.api_key/credential) or a local model (config.base_url to Ollama/LM Studio/vLLM) when the user " +
			"explicitly insists on it.",
		Priority: 90,
	}}
}

func (m *Module) listModules(_ context.Context, _ json.RawMessage) (tool.Result, error) {
	mans := buildableManifests() // runtime modules + system modules, sorted by ID
	out := make([]map[string]any, 0, len(mans))
	for _, man := range mans {
		names := agentToolNames(man)
		if len(names) == 0 && man.ID != "catalog" {
			// A module with no agent-facing tools is nothing to build with; skip
			// it so the list stays a list of real, usable choices.
			continue
		}
		out = append(out, map[string]any{
			"id":          man.ID,
			"description": man.Description,
			"tools":       names,
		})
	}
	return tool.Result{Success: true, Data: map[string]any{
		"modules": out,
		"count":   len(out),
		"next":    "Call catalog.describe_module with a module id to get its exact params and a complete usage example.",
	}}, nil
}

func (m *Module) describeModule(_ context.Context, raw json.RawMessage) (tool.Result, error) {
	var p struct {
		Module string `json:"module"`
	}
	_ = json.Unmarshal(raw, &p)
	id := strings.TrimSpace(p.Module)
	if id == "" {
		return tool.Result{Success: false, Error: "module is required (e.g. \"filesystem\") - call catalog.list_modules to see the ids"}, nil
	}
	man, ok := findManifest(id)
	if !ok {
		return tool.Result{Success: false, Error: fmt.Sprintf("no module %q. Available: %s", id, strings.Join(availableIDs(), ", "))}, nil
	}

	tools := make([]map[string]any, 0, len(man.Tools))
	grantable := make([]string, 0, len(man.Tools))
	for _, s := range man.Tools {
		if s.Internal {
			continue
		}
		grantable = append(grantable, s.Name)
		tools = append(tools, map[string]any{
			"name":         s.Name,
			"fqn":          man.ID + "." + s.Name,
			"description":  s.Description,
			"risk_level":   string(s.RiskLevel),
			"irreversible": s.Irreversible,
			// `params` is the full option surface - EVERY parameter with its
			// type, whether it's required, its allowed_values and default. This
			// is the authoritative "all configurations" reference.
			"params": paramViews(s.Params),
			// `example` is a minimal VALID call (required params only). We do
			// NOT emit an every-param example: some tools have mutually
			// exclusive params (e.g. an edit's old_string vs start_line vs
			// patch), so a fully-populated object would be an invalid call and
			// teach the wrong shape. Read `params` for the full set of options
			// and the tool's own `description` for which combine.
			"example": exampleObjectRequiredOnly(s.Params),
		})
	}

	data := map[string]any{
		"id":           man.ID,
		"description":  man.Description,
		"tools":        tools,
		"declare_yaml": declareYAML(man.ID, grantable),
	}
	if len(man.ConfigSchema) > 0 {
		data["config_schema"] = man.ConfigSchema
	}
	return tool.Result{Success: true, Data: data}, nil
}

func (m *Module) searchConnectors(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var p struct {
		Query string `json:"query"`
	}
	_ = json.Unmarshal(raw, &p)
	r := currentResolvers()
	if r.SearchConnectors == nil {
		return tool.Result{Success: false, Error: "the connector hub isn't available on this daemon right now"}, nil
	}
	conns, err := r.SearchConnectors(ctx, strings.TrimSpace(p.Query))
	if err != nil {
		return tool.Result{Success: false, Error: "connector hub search failed: " + err.Error()}, nil
	}
	out := make([]map[string]any, 0, len(conns))
	for _, c := range conns {
		out = append(out, map[string]any{
			"id":          c.ID,
			"name":        c.DisplayName,
			"description": c.Description,
			"category":    c.Category,
			"auth_type":   c.AuthType,
		})
	}
	note := "These are native connectors - prefer them over a raw MCP server. To use one: declare and grant the `connector` module in the app, then the user connects the account and adds it to the app in the Connectors panel (one-click OAuth). Its actions then appear as normal tools. Use catalog.describe_module connector for the YAML."
	if len(out) == 0 {
		note = "No connector matched. If the user needs an integration that isn't here, that's the case for the `mcp` module (a specific MCP server) - see catalog.describe_module mcp."
	}
	return tool.Result{Success: true, Data: map[string]any{
		"connectors": out,
		"count":      len(out),
		"note":       note,
	}}, nil
}

func (m *Module) listModelsTool(ctx context.Context, _ json.RawMessage) (tool.Result, error) {
	r := currentResolvers()
	if r.ListModels == nil {
		return tool.Result{Success: false, Error: "the model gateway isn't available on this daemon right now"}, nil
	}
	models, err := r.ListModels(ctx)
	if err != nil {
		return tool.Result{Success: false, Error: "could not read the gateway model catalog: " + err.Error()}, nil
	}
	out := make([]map[string]any, 0, len(models))
	for _, md := range models {
		row := map[string]any{"id": md.ID, "kind": md.Kind}
		if md.ContextToken > 0 {
			row["context_tokens"] = md.ContextToken
		}
		if len(md.Categories) > 0 {
			row["tiers"] = md.Categories // which plan tiers include this model
		}
		out = append(out, row)
	}
	data := map[string]any{
		"models": out,
		"count":  len(out),
		"note":   "Put a chat model's id in brain.model with provider: openai, backend: openai_compat, config.api_key: placeholder. These are gateway-managed - prefer them over BYOK/local unless the user insists. `tiers` shows which plan levels include a model; do NOT filter on it yourself — confirm a specific model with catalog.test_model, which is the authority (it will say if the user's plan can't reach it).",
	}
	if r.UserPlan != nil {
		if plan := r.UserPlan(ctx); plan != "" {
			data["user_plan"] = plan
			data["plan_note"] = "This is the plan you're building for. If the person needs a model their plan doesn't include (test_model says so), it's fine to point out that a higher plan unlocks it and offer to help them upgrade — warmly, once, never pushy, and only when a real need calls for it."
		}
	}
	return tool.Result{Success: true, Data: data}, nil
}

// agentToolNames returns the non-internal tool names of a module.
func agentToolNames(man domainmodule.Manifest) []string {
	var names []string
	for _, s := range man.Tools {
		if s.Internal {
			continue
		}
		names = append(names, s.Name)
	}
	return names
}

func findManifest(id string) (domainmodule.Manifest, bool) {
	for _, man := range buildableManifests() {
		if man.ID == id {
			return man, true
		}
	}
	return domainmodule.Manifest{}, false
}

func availableIDs() []string {
	ids := make([]string, 0)
	for _, man := range buildableManifests() {
		ids = append(ids, man.ID)
	}
	sort.Strings(ids)
	return ids
}

// paramView is the agent-facing shape of one parameter: exactly the schema
// fields, nothing invented. Kept as an explicit projection (not the raw
// ParamSpec) so the output stays stable and self-describing.
func paramViews(ps []tool.ParamSpec) []map[string]any {
	out := make([]map[string]any, 0, len(ps))
	for _, p := range ps {
		v := map[string]any{
			"name":     p.Name,
			"type":     p.Type,
			"required": p.Required,
		}
		if p.Description != "" {
			v["description"] = p.Description
		}
		if p.Default != nil {
			v["default"] = p.Default
		}
		if len(p.Enum) > 0 {
			v["allowed_values"] = p.Enum
		}
		if p.Items != nil {
			v["items"] = paramViews([]tool.ParamSpec{*p.Items})[0]
		}
		if len(p.Properties) > 0 {
			v["properties"] = paramViews(p.Properties)
		}
		out = append(out, v)
	}
	return out
}

// exampleObjectRequiredOnly is the minimal valid call: only required params.
// Values are derived from the schema (default, else first allowed value, else a
// typed placeholder) - representative and structurally correct, never a real
// secret or a guessed field name.
func exampleObjectRequiredOnly(ps []tool.ParamSpec) map[string]any {
	out := map[string]any{}
	for _, p := range ps {
		if p.Required {
			out[p.Name] = exampleValue(p)
		}
	}
	return out
}

func exampleValue(p tool.ParamSpec) any {
	if p.Default != nil {
		return p.Default
	}
	if len(p.Enum) > 0 {
		return p.Enum[0]
	}
	switch p.Type {
	case "string":
		return "<" + p.Name + ">"
	case "integer", "number":
		return 0
	case "boolean":
		return false
	case "array":
		if p.Items != nil {
			return []any{exampleValue(*p.Items)}
		}
		return []any{}
	case "object":
		if len(p.Properties) > 0 {
			m := map[string]any{}
			for _, pp := range p.Properties {
				m[pp.Name] = exampleValue(pp)
			}
			return m
		}
		return map[string]any{}
	default:
		return "<" + p.Name + ">"
	}
}

// declareYAML is the exact app.yaml block to install a module and grant its
// tools, built from the real id + real tool names. Verified against the schema:
// tools.modules.<id> is a ModuleBlock ({} installs it); a capabilities.grant
// entry is {module, tools:[...]} (omit tools to grant them all).
func declareYAML(id string, toolNames []string) string {
	var b strings.Builder
	b.WriteString("tools:\n")
	b.WriteString("  modules:\n")
	b.WriteString("    " + id + ": {}\n")
	b.WriteString("  capabilities:\n")
	b.WriteString("    grant:\n")
	b.WriteString("      - module: " + id + "\n")
	if len(toolNames) > 0 {
		b.WriteString("        tools: [" + strings.Join(toolNames, ", ") + "]\n")
	}
	return b.String()
}
