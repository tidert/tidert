package connector

import (
	domainmodule "github.com/fluxrt/fluxrt/runtime/internal/domain/module"
	"github.com/fluxrt/fluxrt/runtime/pkg/module"
)

// The connector module is ALWAYS registered: it is the connector system, not an
// experiment, so the compiler must always know it (apps declare tools.modules.connector
// and validate everywhere - tests, CI, dev - not only where the Hub is live).
// The Hub client is optional: NewClient returns nil when FLUXRT_CONNECTORS_URL /
// _SECRET are unset, and the module degrades gracefully (no live tools, clear
// invoke error) instead of panicking.
func init() {
	client, _ := NewClient()
	module.MustRegister(func() domainmodule.Module { return NewModule(client) })
}
