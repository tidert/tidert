package server

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/policy"
	"github.com/fluxrt/fluxrt/runtime/internal/application/toolname"
	domainmodule "github.com/fluxrt/fluxrt/runtime/internal/domain/module"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/mcpservers"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/safego"
	"github.com/fluxrt/fluxrt/runtime/internal/transport/server/mcpoauth"
	"github.com/fluxrt/fluxrt/runtime/pkg/module"
)

type mcpCatalog struct {
	registry *module.Registry
	apps     appmgr.Manager
	oauth    *mcpoauth.Service
	managed  *mcpservers.Store

	mu    sync.RWMutex
	byApp map[string][]policy.AvailableAction
	// bySpec is keyed like byApp, then by tool: another app's server of the
	// same name never decides the risk of this app's tools.
	bySpec map[string]map[string]*tool.Spec

	fetchedAt  map[string]time.Time
	refreshing map[string]bool
	// seenAt is when each MCP server (its module id) last listed tools, per cache key: a server that does not answer
	// a listing keeps its last tools for mcpKeepUnreachable
	seenAt   map[string]map[string]time.Time
	now      func() time.Time
	onChange func(appID string)
}

const mcpCatalogFresh = 2 * time.Minute

// mcpKeepUnreachable: how long a server that stops answering its listing keeps its last tools. A listing it does not
// answer drops all of them, and an empty list stored over the good one refused every call to its tools (2026-12-03,
// 138 calls in one turn: « tool spec unavailable »). Past this, the server is gone and its tools go too.
const mcpKeepUnreachable = 30 * time.Minute

// mcpRelistAfter: a call to a tool the cache lacks lists the servers again at once, at most this often, instead of
// being refused until the background refresh.
const mcpRelistAfter = 15 * time.Second

func newMCPCatalog(reg *module.Registry, apps appmgr.Manager, oauth *mcpoauth.Service, managed *mcpservers.Store) *mcpCatalog {
	return &mcpCatalog{
		registry: reg, apps: apps, oauth: oauth, managed: managed,
		byApp:      map[string][]policy.AvailableAction{},
		bySpec:     map[string]map[string]*tool.Spec{},
		fetchedAt:  map[string]time.Time{},
		refreshing: map[string]bool{},
		seenAt:     map[string]map[string]time.Time{},
		now:        time.Now,
	}
}

func (mc *mcpCatalog) injectListingAuth(ctx context.Context, appID, userID string, cfg map[string]any) context.Context {
	if mc.oauth == nil {
		return ctx
	}
	servers, _ := schema.NormalizeServers(cfg["servers"])
	byServer := make(map[string]module.AuthContext)
	for id, sc := range servers {
		if !sc.Auth.PerUser() {
			continue
		}
		ac := mc.oauth.ListingAuthContext(ctx, sc.Auth, userID, appID, id)
		if ac == nil {
			continue
		}
		byServer[id] = module.AuthContext{
			Token:        ac.Token,
			TokenType:    ac.TokenType,
			EnvTokenVar:  ac.EnvTokenVar,
			ExpiresAt:    ac.ExpiresAt,
			Provider:     ac.Provider,
			RefreshToken: ac.RefreshToken,
			Scope:        ac.Scope,
			ClientID:     ac.ClientID,
			ClientSecret: ac.ClientSecret,
		}
	}
	if len(byServer) == 0 {
		return ctx
	}
	return module.WithListingAuth(ctx, byServer)
}

func (mc *mcpCatalog) forApp(appID, userID string) []policy.AvailableAction {
	if mc == nil || mc.registry == nil || appID == "" {
		return nil
	}
	cacheKey := appID + "\x00" + userID
	mc.mu.Lock()
	cached, ok := mc.byApp[cacheKey]
	stale := ok && mc.now().Sub(mc.fetchedAt[cacheKey]) >= mcpCatalogFresh && !mc.refreshing[cacheKey]
	if stale {
		mc.refreshing[cacheKey] = true
	}
	mc.mu.Unlock()
	if stale {
		safego.Go("server.refresh", func() { mc.refresh(appID, userID, cacheKey) })
	}
	if ok {
		return cached
	}
	actions := mc.fetch(appID, userID)
	mc.store(cacheKey, actions)
	return actions
}

func (mc *mcpCatalog) refresh(appID, userID, cacheKey string) {
	actions := mc.fetch(appID, userID)
	mc.mu.RLock()
	before := actionsSignature(mc.byApp[cacheKey])
	mc.mu.RUnlock()
	mc.store(cacheKey, actions)
	mc.mu.Lock()
	delete(mc.refreshing, cacheKey)
	onChange := mc.onChange
	mc.mu.Unlock()
	if onChange != nil && actionsSignature(actions) != before {
		onChange(appID)
	}
}

func (mc *mcpCatalog) store(cacheKey string, actions []policy.AvailableAction) {
	now := mc.now()
	mc.mu.Lock()
	seen := make(map[string]time.Time)
	for i := range actions {
		seen[actions[i].Module] = now
	}
	before := mc.seenAt[cacheKey]
	for _, a := range mc.byApp[cacheKey] {
		if _, listed := seen[a.Module]; listed {
			continue
		}
		if at, ok := before[a.Module]; ok && now.Sub(at) < mcpKeepUnreachable {
			actions = append(actions, a) // its server did not answer this listing: keep its last tools
		}
	}
	for mod, at := range before {
		if _, listed := seen[mod]; !listed && now.Sub(at) < mcpKeepUnreachable {
			seen[mod] = at
		}
	}
	mc.seenAt[cacheKey] = seen
	mc.mu.Unlock()
	specs := make(map[string]*tool.Spec, len(actions))
	for i := range actions {
		if actions[i].Spec != nil {
			specs[actions[i].Spec.Name] = actions[i].Spec
		}
	}
	mc.mu.Lock()
	mc.byApp[cacheKey] = actions
	mc.bySpec[cacheKey] = specs
	mc.fetchedAt[cacheKey] = mc.now()
	mc.mu.Unlock()
}

func actionsSignature(actions []policy.AvailableAction) string {
	raw, err := json.Marshal(actions)
	if err != nil {
		return ""
	}
	return string(raw)
}

func (mc *mcpCatalog) lookupSpec(appID, userID, moduleID, action string) *tool.Spec {
	if mc == nil || appID == "" {
		return nil
	}
	mc.forApp(appID, userID)
	key, name := appID+"\x00"+userID, moduleID+"."+action
	if s := mc.spec(key, name); s != nil {
		return s
	}
	mc.mu.Lock()
	due := mc.now().Sub(mc.fetchedAt[key]) >= mcpRelistAfter && !mc.refreshing[key]
	if due {
		mc.refreshing[key] = true
	}
	mc.mu.Unlock()
	if !due {
		return nil
	}
	mc.refresh(appID, userID, key)
	return mc.spec(key, name)
}

func (mc *mcpCatalog) spec(key, name string) *tool.Spec {
	mc.mu.RLock()
	defer mc.mu.RUnlock()
	return mc.bySpec[key][name]
}

func (mc *mcpCatalog) invalidate(appID string) {
	if mc == nil {
		return
	}
	mc.mu.Lock()
	defer mc.mu.Unlock()
	if appID == "" {
		mc.byApp = map[string][]policy.AvailableAction{}
		mc.bySpec = map[string]map[string]*tool.Spec{}
		mc.fetchedAt = map[string]time.Time{}
		mc.seenAt = map[string]map[string]time.Time{}
		return
	}
	prefix := appID + "\x00"
	for k := range mc.byApp {
		if k == appID || strings.HasPrefix(k, prefix) {
			delete(mc.byApp, k)
			delete(mc.bySpec, k)
			delete(mc.fetchedAt, k)
			delete(mc.seenAt, k)
		}
	}
}

func (mc *mcpCatalog) fetch(appID, userID string) []policy.AvailableAction {
	// Copy before mutating: appMCPConfig returns the app's own live
	// Definition.Tools.Modules["mcp"].Config map, shared across every caller
	// of this app - writing a merged "servers" value into it directly would
	// leak one user's managed servers into every other user's (and every
	// future anonymous) view of the same app.
	cfg := cloneShallow(mc.appMCPConfig(appID))
	mc.mergeManagedServers(cfg, userID)
	if len(cfg) == 0 {
		return nil
	}
	mod, err := mc.registry.Get("mcp")
	if err != nil || mod == nil {
		return nil
	}
	ctx := module.WithModuleConfig(context.Background(), cfg)
	ctx = tool.WithIdentity(ctx, tool.Identity{AppID: appID, ModuleID: "mcp", UserID: userID})
	ctx = mc.injectListingAuth(ctx, appID, userID, cfg)

	specs := mcpLiveSpecs(ctx, mod)
	out := make([]policy.AvailableAction, 0, len(specs))
	for i := range specs {
		modID, action := toolname.SplitFQN(toolname.Canonicalize(specs[i].Name))
		if modID == "" || action == "" {
			continue
		}
		fqn := specs[i]
		fqn.Name = modID + "." + action
		out = append(out, policy.AvailableAction{Module: modID, Action: action, Spec: &fqn})
	}
	return out
}

// mergeManagedServers adds a bare entry for every MCP server the calling
// user has personally installed (POST /api/mcp/servers) that the app's own
// static tools.modules.mcp.config.servers doesn't already declare. A bare
// entry (no command/url/transport of its own) is exactly what
// mcp.Module.resolveServer treats as "try the caller's managed vault first"
// - this only makes that existing, already-tested resolution path reachable
// from real discovery, it does not duplicate its credential handling.
func cloneShallow(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func (mc *mcpCatalog) mergeManagedServers(cfg map[string]any, userID string) {
	if mc.managed == nil || userID == "" {
		return
	}
	list, err := mc.managed.List(context.Background(), userID)
	if err != nil || len(list) == 0 {
		return
	}
	existing, _ := schema.NormalizeServers(cfg["servers"])
	merged := make(map[string]any, len(existing)+len(list))
	for id, sc := range existing {
		b, err := json.Marshal(sc)
		if err != nil {
			continue
		}
		var m map[string]any
		if json.Unmarshal(b, &m) == nil {
			merged[id] = m
		}
	}
	for _, srv := range list {
		if _, declared := merged[srv.ServerID]; declared {
			continue
		}
		merged[srv.ServerID] = map[string]any{}
	}
	cfg["servers"] = merged
}

func (mc *mcpCatalog) appMCPConfig(appID string) map[string]any {
	if mc.apps == nil {
		return nil
	}
	rt, err := mc.apps.Get(context.Background(), appID)
	if err != nil || rt == nil || rt.Definition == nil || rt.Definition.Tools == nil {
		return nil
	}
	blk, ok := rt.Definition.Tools.Modules["mcp"]
	if !ok {
		return nil
	}
	return blk.Config
}

func mcpLiveSpecs(ctx context.Context, mod domainmodule.Module) []tool.Spec {
	if pm, ok := mod.(interface {
		Tools(context.Context) []tool.Spec
	}); ok {
		return pm.Tools(ctx)
	}
	if lt, ok := mod.(domainmodule.LiveTooler); ok {
		return lt.LiveTools(ctx)
	}
	return nil
}

func isMCPModule(moduleID string) bool {
	return moduleID == "mcp" || strings.HasPrefix(moduleID, "mcp_")
}
