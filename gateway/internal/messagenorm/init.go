package messagenorm

// init wires the default rule chains into the package-level registry.
//
// Universal rules are frozen here — they apply to every request.
// Per-provider rules + per-model rules are registered via separate
// init() calls in their own files (rules_<provider>.go), each calling
// registry.setProviderRules(ProviderX, ...). Go runs init() functions
// in file-lexical order WITHIN a package, but the package-level
// `registry` var is initialised first (Go spec guarantees variable
// initialisation precedes init()), so by the time any rules_*.go's
// init() runs, registry exists and is empty.
func init() {
	registry.setUniversalRules(universalRules())
}
