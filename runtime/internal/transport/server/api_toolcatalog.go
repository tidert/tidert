package server

import (
	"net/http"
	"sort"

	"github.com/go-chi/chi/v5"

	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
	"github.com/tidert/tidert/runtime/internal/application/policy"
	"github.com/tidert/tidert/runtime/internal/domain/tool"
)

type toolCatalogParam struct {
	Name        string             `json:"name"`
	Type        string             `json:"type,omitempty"`
	Description string             `json:"description,omitempty"`
	Required    bool               `json:"required,omitempty"`
	Default     any                `json:"default,omitempty"`
	Enum        []any              `json:"enum,omitempty"`
	Items       *toolCatalogParam  `json:"items,omitempty"`
	Properties  []toolCatalogParam `json:"properties,omitempty"`
}

type toolCatalogAction struct {
	Name         string             `json:"name"`
	FQN          string             `json:"fqn"`
	Description  string             `json:"description,omitempty"`
	RiskLevel    string             `json:"risk_level,omitempty"`
	Irreversible bool               `json:"irreversible,omitempty"`
	Permissions  []string           `json:"permissions,omitempty"`
	Tags         []string           `json:"tags,omitempty"`
	Params       []toolCatalogParam `json:"params,omitempty"`
	// Output: JSON Schema of the result shape, when the module declared one
	// (module.SchemaFromType at registration). Absent means genuinely
	// undeclared, not "no output".
	Output map[string]any `json:"output,omitempty"`
}

func toolCatalogParams(in []tool.ParamSpec) []toolCatalogParam {
	if len(in) == 0 {
		return nil
	}
	out := make([]toolCatalogParam, 0, len(in))
	for _, p := range in {
		entry := toolCatalogParam{
			Name:        p.Name,
			Type:        p.Type,
			Description: p.Description,
			Required:    p.Required,
			Default:     p.Default,
			Enum:        p.Enum,
			Properties:  toolCatalogParams(p.Properties),
		}
		if p.Items != nil {
			items := toolCatalogParams([]tool.ParamSpec{*p.Items})
			if len(items) == 1 {
				entry.Items = &items[0]
			}
		}
		out = append(out, entry)
	}
	return out
}

type toolCatalogModule struct {
	ID          string              `json:"id"`
	Description string              `json:"description,omitempty"`
	Actions     []toolCatalogAction `json:"actions"`
}

func (d *Daemon) appToolCatalog(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "app_id")
	if !d.appVisibleGate(w, r, appID) {
		return
	}
	ra, err := d.appMgr.Get(r.Context(), appID)
	if err != nil || ra == nil || ra.Definition == nil {
		writeError(w, http.StatusNotFound, "not_found", "app not found")
		return
	}

	var selectedAgent *schema.Agent
	if agentID := r.URL.Query().Get("agent"); agentID != "" {
		for i := range ra.Definition.Agents {
			if ra.Definition.Agents[i].ID == agentID {
				selectedAgent = &ra.Definition.Agents[i]
				break
			}
		}
	}

	all := registryActions{
		Registry:  d.modules,
		Apps:      d.appMgr,
		MCP:       d.mcpCatalog,
		Connector: d.hubToolCat,
	}.ForApp(appID, userIDOf(r.Context()))

	visible := all
	if ra.Definition.Tools != nil {
		visible = policy.BuildAgentToolset(true, ra.Definition.Tools.Capabilities, selectedAgent, all)
	}

	modulesByID := map[string]*toolCatalogModule{}
	if ra.Definition.Tools != nil {
		for moduleID := range ra.Definition.Tools.Modules {
			entry := &toolCatalogModule{ID: moduleID, Actions: []toolCatalogAction{}}
			if man, ok := d.modules.Manifest(moduleID); ok {
				entry.Description = man.Description
			}
			modulesByID[moduleID] = entry
		}
	}

	for _, act := range visible {
		entry := modulesByID[act.Module]
		if entry == nil {
			entry = &toolCatalogModule{ID: act.Module, Actions: []toolCatalogAction{}}
			modulesByID[act.Module] = entry
		}
		if entry.Description == "" && act.Spec != nil {
			entry.Description = act.Spec.Description
		}
		action := toolCatalogAction{
			Name: act.Action,
			FQN:  act.Module + "." + act.Action,
		}
		if act.Spec != nil {
			action.Description = act.Spec.Description
			action.RiskLevel = string(act.Spec.RiskLevel)
			action.Irreversible = act.Spec.Irreversible
			action.Permissions = act.Spec.Permissions
			action.Tags = act.Spec.Tags
			action.Params = toolCatalogParams(act.Spec.Params)
			action.Output = act.Spec.Output
		}
		entry.Actions = append(entry.Actions, action)
	}

	modules := make([]toolCatalogModule, 0, len(modulesByID))
	for _, module := range modulesByID {
		sort.Slice(module.Actions, func(i, j int) bool {
			return module.Actions[i].Name < module.Actions[j].Name
		})
		modules = append(modules, *module)
	}
	sort.Slice(modules, func(i, j int) bool { return modules[i].ID < modules[j].ID })

	writeJSON(w, http.StatusOK, map[string]any{
		"app_id":  appID,
		"agent":   r.URL.Query().Get("agent"),
		"modules": modules,
		"count":   len(modules),
	})
}
