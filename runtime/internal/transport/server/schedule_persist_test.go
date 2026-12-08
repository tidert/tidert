package server

import (
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/modulesettings"
)

// The schedule delta persistPerUserSchedule writes must (1) land at exactly the
// path pushTriggersAs reads — providers.<name>.config.schedule — and (2) merge
// onto existing channels deltas WITHOUT dropping the user's other settings
// (e.g. a secret stored on the same provider). Set() replaces the whole blob, so
// getting the merge right is what keeps the fix from wiping secrets.
func TestPerUserScheduleDelta_MergesWithoutWipingExisting(t *testing.T) {
	const provider = "market_cron"

	// What the user already has stored for this app's channels module: a secret
	// on the same provider, plus a second provider entirely.
	existing := map[string]any{
		"providers": map[string]any{
			provider: map[string]any{
				"config": map[string]any{"api_token": "SEKRET"},
			},
			"other": map[string]any{
				"config": map[string]any{"schedule": "0 0 * * *"},
			},
		},
	}

	// Same shape persistPerUserSchedule builds.
	delta := map[string]any{
		"providers": map[string]any{
			provider: map[string]any{
				"config": map[string]any{"schedule": "*/15 * * * *", "timezone": "Europe/Paris"},
			},
		},
	}

	merged := modulesettings.DeepMerge(existing, delta)

	dig := func(m map[string]any, path ...string) any {
		var cur any = m
		for _, k := range path {
			mm, ok := cur.(map[string]any)
			if !ok {
				return nil
			}
			cur = mm[k]
		}
		return cur
	}

	if got := dig(merged, "providers", provider, "config", "schedule"); got != "*/15 * * * *" {
		t.Fatalf("schedule not set at providers.%s.config.schedule: got %v", provider, got)
	}
	if got := dig(merged, "providers", provider, "config", "timezone"); got != "Europe/Paris" {
		t.Fatalf("timezone not set: got %v", got)
	}
	// The pre-existing secret on the SAME provider must survive.
	if got := dig(merged, "providers", provider, "config", "api_token"); got != "SEKRET" {
		t.Fatalf("existing secret wiped by schedule write: got %v", got)
	}
	// The unrelated second provider must survive untouched.
	if got := dig(merged, "providers", "other", "config", "schedule"); got != "0 0 * * *" {
		t.Fatalf("unrelated provider clobbered: got %v", got)
	}
}
