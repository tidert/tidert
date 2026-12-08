package server

import (
	"context"
	"sync"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/policy"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/connector"
)

// hubToolCatalog surfaces the Connector Hub's tools to the runtime, per (user,
// app). It is the single source of connector tools: the Hub already applies the
// associated∩connected gate, so this just maps its answer into the runtime's
// AvailableAction shape. Every tool lives under one module id, connector.ModuleID,
// so the FQN is connector.<hub tool name> (e.g. connector.gmail.search_messages),
// which is what lets the catalog scale to every connector uniformly.
//
// The tool set is per user (associations + connections are per user), so it is
// resolved live and cached only briefly per (user,app): the runtime never bakes
// it into the per-app context cache, which would leak one user's tools to another
// and never refresh.
type hubToolCatalog struct {
	client *connector.Client
	mu     sync.Mutex
	byKey  map[string]*connectorEntry
	pruned time.Time
	bySpec sync.Map // fqn -> *tool.Spec, for LookupToolSpec
}

// Every visitor of a published agent is its own (user, app): entries unused
// this long are dropped so the cache does not grow with each new visitor.
const connectorEntryIdle = 15 * time.Minute

const connectorModuleID = connector.ModuleID

// connectorCacheTTL bounds how long a (user,app) tool set is served without a
// fresh Hub read. Association changes made through the daemon invalidate the
// entry immediately (see Invalidate); this TTL only backstops changes that land
// on the Hub directly (OAuth connect/refresh/disconnect) — short enough to feel
// live, long enough that a busy conversation never hammers the Hub.
const connectorCacheTTL = 10 * time.Second

// connectorFetchTimeout caps the per-turn Hub read so a slow or unreachable Hub
// can never stall a turn; on timeout the last known set is served (stale-on-error).
const connectorFetchTimeout = 4 * time.Second

type connectorEntry struct {
	mu        sync.Mutex // serialises refreshes for this key (dedupes concurrent turns)
	actions   []policy.AvailableAction
	fetchedAt time.Time
	loaded    bool
}

func newHubToolCatalog(c *connector.Client) *hubToolCatalog {
	return &hubToolCatalog{client: c, byKey: map[string]*connectorEntry{}}
}

func (cc *hubToolCatalog) entry(key string) *connectorEntry {
	cc.mu.Lock()
	defer cc.mu.Unlock()
	if now := time.Now(); now.Sub(cc.pruned) > connectorEntryIdle {
		cc.pruned = now
		for k, old := range cc.byKey {
			if k != key && old.mu.TryLock() {
				if now.Sub(old.fetchedAt) > connectorEntryIdle {
					delete(cc.byKey, k)
				}
				old.mu.Unlock()
			}
		}
	}
	e := cc.byKey[key]
	if e == nil {
		e = &connectorEntry{}
		cc.byKey[key] = e
	}
	return e
}

// ForUserApp returns the connector tools usable by (userID, appID), gated by the
// Hub. TTL-cached per (user,app); a stale set is served on refresh error/timeout
// so a Hub blip never drops the agent's tools mid-conversation, and a turn never
// blocks longer than connectorFetchTimeout.
func (cc *hubToolCatalog) ForUserApp(ctx context.Context, appID, userID string) []policy.AvailableAction {
	if cc == nil || cc.client == nil || appID == "" || userID == "" {
		return nil
	}
	e := cc.entry(appID + "\x00" + userID)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.loaded && time.Since(e.fetchedAt) < connectorCacheTTL {
		return e.actions
	}
	fctx, cancel := context.WithTimeout(ctx, connectorFetchTimeout)
	defer cancel()
	items, err := cc.client.ListTools(fctx, userID, appID)
	if err != nil {
		if e.loaded {
			return e.actions
		}
		return nil
	}
	actions := make([]policy.AvailableAction, 0, len(items))
	for _, it := range items {
		spec := connector.SpecFor(it)
		s := spec
		cc.bySpec.Store(s.Name, &s)
		actions = append(actions, policy.AvailableAction{
			Module: connectorModuleID,
			Action: it.Name,
			Spec:   &s,
		})
	}
	e.actions, e.fetchedAt, e.loaded = actions, time.Now(), true
	return actions
}

// forApp is the non-runtime accessor (UI catalog / policy lookup): same cache,
// background context.
func (cc *hubToolCatalog) forApp(appID, userID string) []policy.AvailableAction {
	return cc.ForUserApp(context.Background(), appID, userID)
}

// Invalidate drops the cached tool set for (appID, userID) so the very next turn
// re-reads it from the Hub. Called when an association changes through the daemon
// (associate/unassociate), so a just-added connector shows up immediately instead
// of waiting out the TTL. The TTL still covers changes made outside the daemon
// (OAuth connect/refresh/disconnect land on the Hub directly).
func (cc *hubToolCatalog) Invalidate(appID, userID string) {
	if cc == nil || appID == "" || userID == "" {
		return
	}
	cc.mu.Lock()
	delete(cc.byKey, appID+"\x00"+userID)
	cc.mu.Unlock()
}

func (cc *hubToolCatalog) lookupSpec(moduleID, action string) *tool.Spec {
	if cc == nil || moduleID != connectorModuleID {
		return nil
	}
	if v, ok := cc.bySpec.Load(connector.FQN(action)); ok {
		return v.(*tool.Spec)
	}
	return nil
}
