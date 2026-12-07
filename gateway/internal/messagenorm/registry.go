package messagenorm

import "sync/atomic"

// registry is the package-level singleton holding every rule chain.
// Lock-free reads via atomic.Pointer: a Normalize() call performs
// at most three Load operations (universal, provider, model) per
// request. No mutex is taken on the hot path; even a hot-reload of
// the rules table via UpdateProviderRules() does not block readers
// because the swap is atomic at the pointer level.
//
// Universal rules are NOT atomic.Pointer-wrapped because they are
// frozen at package init; their slice header is read-only after that
// and Go guarantees data-race-free reads of immutable globals.
var registry = &Registry{}

// Registry is the in-memory store of rule chains. Exported so tests
// can build isolated registries; production code uses the package
// singleton via `registry`.
type Registry struct {
	// universal is the chain applied to every request, regardless of
	// provider. Set once in init(). Read-only afterwards.
	universal []Rule

	// provider[id] is the chain applied to requests targeting that
	// provider. Wrapped in atomic.Pointer so live updates (e.g. via
	// the gateway_provider_quirks SQL table) can swap entire chains
	// without taking a lock that the hot path would contend on.
	provider [numProviders]atomic.Pointer[[]Rule]

	// model holds rules that match by alias pattern (o1/o3,
	// deepseek-reasoner, *-thinking, etc.). Also atomic-pointer so
	// hot-reloadable.
	model atomic.Pointer[[]ModelRule]
}

// setUniversalRules installs the universal chain. Called exactly once
// from init().
func (r *Registry) setUniversalRules(rules []Rule) {
	r.universal = rules
}

// setProviderRules installs the chain for one provider. Atomic swap;
// readers in flight finish with the previous chain.
func (r *Registry) setProviderRules(id ProviderID, rules []Rule) {
	if id >= numProviders {
		return
	}
	// Copy to a fresh slice so future appends by callers don't mutate
	// the chain installed in the registry.
	cp := make([]Rule, len(rules))
	copy(cp, rules)
	r.provider[id].Store(&cp)
}

// setModelRules installs the model-pattern chain. Atomic swap.
func (r *Registry) setModelRules(rules []ModelRule) {
	cp := make([]ModelRule, len(rules))
	copy(cp, rules)
	r.model.Store(&cp)
}

// universalRules returns the read-only universal chain.
func (r *Registry) universalRules() []Rule {
	return r.universal
}

// providerRules returns the chain for one provider, or nil if none
// is installed (a brand-new ProviderID without registered rules).
// Lock-free atomic.Pointer.Load — ~5 ns.
func (r *Registry) providerRules(id ProviderID) []Rule {
	if id >= numProviders {
		return nil
	}
	if p := r.provider[id].Load(); p != nil {
		return *p
	}
	return nil
}

// modelRules returns the model-pattern chain.
func (r *Registry) modelRules() []ModelRule {
	if p := r.model.Load(); p != nil {
		return *p
	}
	return nil
}

// ResetForTest replaces every chain with empty ones. ONLY for use
// from test code: production must NEVER call this because the engine
// degrades to a pure pass-through.
func (r *Registry) ResetForTest() {
	r.universal = nil
	for i := range r.provider {
		empty := []Rule{}
		r.provider[i].Store(&empty)
	}
	empty := []ModelRule{}
	r.model.Store(&empty)
}

// DefaultRegistry returns the package singleton. Exported so tests
// or admin tooling can inspect or hot-swap rules.
func DefaultRegistry() *Registry {
	return registry
}
