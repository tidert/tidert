package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/platform/config"
)

func TestConfig_BuiltinAppsAreChosen(t *testing.T) {
	for yaml, want := range map[string]*[]string{
		"apps: {}\n":                   nil,
		"apps: { builtins: [] }\n":     {},
		"apps: { builtins: [chat] }\n": {"chat"},
	} {
		clearFluxRTEnv(t)
		path := filepath.Join(t.TempDir(), "c.yaml")
		if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := config.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		got := cfg.Apps.Builtins
		if (got == nil) != (want == nil) || (got != nil && len(*got) != len(*want)) || (got != nil && len(*got) == 1 && (*got)[0] != (*want)[0]) {
			t.Errorf("%q: got %v, want %v", yaml, got, want)
		}
	}
}
