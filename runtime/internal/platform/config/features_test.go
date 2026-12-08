package config_test

import (
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/platform/config"
)

func TestConfig_FeaturesFromYAMLAndEnv(t *testing.T) {
	clearFluxRTEnv(t)
	path := writeTempYAML(t, `
server:
  host: 127.0.0.1
features:
  parallel_planning: true
  streamed_tools: false
`)
	t.Setenv("FLUXRT_FEATURES__STREAMED_TOOLS", "true")
	t.Setenv("FLUXRT_FEATURES__TOOL_SEARCH", "false")
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"parallel_planning": true, "streamed_tools": true, "tool_search": false}
	if len(cfg.Features) != len(want) {
		t.Fatalf("features = %v, want %v", cfg.Features, want)
	}
	for name, on := range want {
		if got, ok := cfg.Features[name]; !ok || got != on {
			t.Errorf("%s = %v (set %v), want %v", name, got, ok, on)
		}
	}
}
