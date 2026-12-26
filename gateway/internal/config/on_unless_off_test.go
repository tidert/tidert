package config

import "testing"

func TestOnUnlessOff_TracesAndAPIKeysAreOnUntilTurnedOff(t *testing.T) {
	for value, want := range map[string]bool{"": true, "1": true, "true": true, "on": true, "0": false, "false": false, "off": false, "OFF": false, "no": false} {
		t.Setenv("TIDE_GATEWAY_TRACES", value)
		t.Setenv("TIDE_GATEWAY_API_KEYS_ENABLED", value)
		if got := onUnlessOff("TIDE_GATEWAY_TRACES"); got != want {
			t.Errorf("TIDE_GATEWAY_TRACES=%q: %v, want %v", value, got, want)
		}
		if got := onUnlessOff("TIDE_GATEWAY_API_KEYS_ENABLED"); got != want {
			t.Errorf("TIDE_GATEWAY_API_KEYS_ENABLED=%q: %v, want %v", value, got, want)
		}
	}
}
