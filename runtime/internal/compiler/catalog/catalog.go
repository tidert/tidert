package catalog

import (
	"sort"

	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/pkg/module"
)

type ManifestSource interface {
	Manifests() ([]module.Manifest, error)
}

type ModuleEntry struct {
	Manifest module.Manifest
	Tools    map[string]tool.Spec
}

type Catalog struct {
	modules        map[string]*ModuleEntry
	middleware     map[string]struct{}
	providers      map[string]struct{}
	hookConditions map[string]HookConditionSpec
	hookActions    map[string]HookActionSpec
	widgetFilters  map[string]struct{}
}

func New(sources ...ManifestSource) (*Catalog, error) {
	mods := map[string]*ModuleEntry{}
	// A module whose tool set was fixed by an authoritative source (the live
	// runtime registry). Once capped, a later, non-authoritative source (a
	// hand-maintained manifest file) may enrich config but must NOT add or
	// replace tools - otherwise a stale manifest declaring tools the module
	// doesn't actually implement (e.g. filesystem cp/ls/mkdir) makes the
	// compiler accept grants for tools that fail at runtime.
	capped := map[string]struct{}{}
	merge := func(ms []module.Manifest, runtimeTruth bool) {
		for _, m := range ms {
			entry, ok := mods[m.ID]
			if !ok {
				entry = &ModuleEntry{Manifest: m, Tools: map[string]tool.Spec{}}
				mods[m.ID] = entry
			} else if len(entry.Manifest.ConfigSchema) == 0 && len(m.ConfigSchema) > 0 {
				entry.Manifest.ConfigSchema = m.ConfigSchema
			}
			if _, isCapped := capped[m.ID]; isCapped {
				continue // tools are frozen to the authoritative set
			}
			if runtimeTruth && len(m.Tools) > 0 {
				// Runtime truth: exactly these tools exist. Reset to them (drop
				// anything a prior non-authoritative source added) and freeze.
				entry.Tools = make(map[string]tool.Spec, len(m.Tools))
				for _, t := range m.Tools {
					entry.Tools[t.Name] = t
				}
				capped[m.ID] = struct{}{}
				continue
			}
			for _, t := range m.Tools {
				entry.Tools[t.Name] = t
			}
		}
	}
	// systemModuleManifests() is runtime-verified (memory's 4 tools match the
	// engine dispatcher, agent_spawn's single `agent` tool matches toolname
	// resolution): treat it as authoritative so a stale manifest file cannot add
	// phantom system tools (e.g. memory `recall`, agent_spawn `spawn`) that don't
	// exist at runtime. Modules it leaves tool-less (channels) stay open for the
	// manifest to describe.
	merge(systemModuleManifests(), true)
	for _, src := range sources {
		ms, err := src.Manifests()
		if err != nil {
			return nil, err
		}
		truth := false
		if a, ok := src.(interface{ Authoritative() bool }); ok {
			truth = a.Authoritative()
		}
		merge(ms, truth)
	}
	return &Catalog{
		modules:        mods,
		middleware:     setOf(defaultMiddleware()),
		providers:      setOf(defaultProviders()),
		hookConditions: hookSpecsIndex(HookConditions, func(s HookConditionSpec) string { return s.Name }),
		hookActions:    hookSpecsIndex(HookActions, func(s HookActionSpec) string { return s.Name }),
		widgetFilters:  setOf(WidgetFilters),
	}, nil
}

func Empty() *Catalog {
	c, _ := New()
	return c
}

func (c *Catalog) HasModule(id string) bool { _, ok := c.modules[id]; return ok }

func (c *Catalog) HasTool(moduleID, toolName string) bool {
	entry, ok := c.modules[moduleID]
	if !ok {
		return false
	}
	if toolName == "*" {
		return true
	}
	_, ok = entry.Tools[toolName]
	return ok
}

func (c *Catalog) HasMiddleware(name string) bool { _, ok := c.middleware[name]; return ok }
func (c *Catalog) HasProvider(name string) bool   { _, ok := c.providers[name]; return ok }

func (c *Catalog) ModuleIDs() []string { return sortedKeys(c.modules) }

func (c *Catalog) ToolsFor(id string) []string {
	entry, ok := c.modules[id]
	if !ok {
		return nil
	}
	names := make([]string, 0, len(entry.Tools))
	for n := range entry.Tools {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func (c *Catalog) ToolSpec(moduleID, toolName string) (tool.Spec, bool) {
	entry, ok := c.modules[moduleID]
	if !ok {
		return tool.Spec{}, false
	}
	spec, ok := entry.Tools[toolName]
	return spec, ok
}

func (c *Catalog) ConfigSchema(moduleID string) (map[string]any, bool) {
	entry, ok := c.modules[moduleID]
	if !ok {
		return nil, false
	}
	return entry.Manifest.ConfigSchema, len(entry.Manifest.ConfigSchema) > 0
}

func (c *Catalog) CompatibleMiddleware(moduleID string) ([]string, bool) {
	entry, ok := c.modules[moduleID]
	if !ok {
		return nil, false
	}
	if len(entry.Manifest.CompatibleMiddleware) == 0 {
		return nil, false
	}
	return entry.Manifest.CompatibleMiddleware, true
}

func (c *Catalog) MiddlewareNames() []string { return sortedSet(c.middleware) }
func (c *Catalog) Providers() []string       { return sortedSet(c.providers) }

func setOf(list []string) map[string]struct{} {
	out := make(map[string]struct{}, len(list))
	for _, s := range list {
		out[s] = struct{}{}
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortedSet(m map[string]struct{}) []string { return sortedKeys(m) }
