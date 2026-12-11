package server

import (
	"testing"

	"github.com/tidert/tidert/runtime/internal/platform/hostenv"
)

func TestResolveSecretPlaceholders_TheDaemonsEnvironmentOnlyWhenAllowed(t *testing.T) {
	t.Setenv("DAEMON_DSN", "postgres://secret")
	t.Cleanup(func() { hostenv.Allow(false, nil) })
	none := func(string) (string, bool) { return "", false }

	hostenv.Allow(false, nil)
	if got := resolveSecretPlaceholders("{{env.DAEMON_DSN}}", none); got != "{{env.DAEMON_DSN}}" {
		t.Fatalf("a channel or tool config read the daemon's environment: %v", got)
	}
	hostenv.Allow(false, []string{"DAEMON_DSN"})
	if got := resolveSecretPlaceholders("{{env.DAEMON_DSN}}", none); got != "postgres://secret" {
		t.Fatalf("an allowed variable is resolved: %v", got)
	}
}
