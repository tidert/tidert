package server

import (
	"log/slog"

	"github.com/fluxrt/fluxrt/runtime/internal/application/agentrun"
	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/pkg/module"
)

// Host pieces a harness can be tested against without the whole daemon.

// NewContextCompactor is the daemon's emergency compactor. nonBlocking makes it apply a
// prepared summary or truncate instead of summarizing inline.
func NewContextCompactor(store *sessionstore.Bus, apps appmgr.Manager, client chatLLM, logger *slog.Logger, nonBlocking bool) agentrun.EmergencyCompactor {
	c := newContextCompactor(store, apps, client, logger)
	c.nonBlocking = nonBlocking
	return c
}

// RegistryActions lists the module actions of a registry as the prompt builder sees them.
func RegistryActions(reg *module.Registry) agentrun.AvailableActions {
	return registryActions{Registry: reg}
}

// RegistryContributors gathers the prompt sections the registry's modules contribute.
func RegistryContributors(reg *module.Registry) agentrun.PromptContributors {
	return registryContributors{Registry: reg}
}

// IsSessionRunning reports whether a turn is in flight for the session.
func (d *Daemon) IsSessionRunning(sessionID string) bool {
	return d.sessionRunner != nil && d.sessionRunner.IsRunning(sessionID)
}

// ForgetApp drops every cache the daemon keeps for an app.
func (d *Daemon) ForgetApp(appID string) { d.forgetApp(appID) }
