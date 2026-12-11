package server

import (
	"testing"

	"github.com/tidert/tidert/runtime/internal/platform/config"
)

// A server where several users sign in runs every agent command in the
// sandbox and keeps agents off internal addresses, like the cloud does; only
// a local daemon without authentication (one user, their own machine) skips it.
func TestAgentIsolation_ASharedServerIsolatesAgentCommands(t *testing.T) {
	cases := []struct {
		name         string
		cloud, auth  bool
		wantIsolated bool
	}{
		{"local daemon, one user", false, false, false},
		{"self-hosted server with sign-in", false, true, true},
		{"cloud", true, true, true},
		{"cloud without sign-in", true, false, true},
	}
	for _, c := range cases {
		cfg := config.Defaults()
		cfg.Server.Cloud = c.cloud
		cfg.Auth.Enabled = c.auth
		if got := isolatesAgents(&cfg); got != c.wantIsolated {
			t.Errorf("%s: isolated=%v, want %v", c.name, got, c.wantIsolated)
		}
	}
}
