package config

import (
	"strings"
	"testing"
)

func TestLoad_EverySwitchTakesOneAndTrue(t *testing.T) {
	for _, v := range []string{"1", "true"} {
		t.Setenv("TIDE_GATEWAY_TRACES", v)
		t.Setenv("TIDE_GATEWAY_TRACES_CONTENT", v)
		t.Setenv("TIDE_GATEWAY_API_KEYS_ENABLED", v)
		cfg := Load()
		if cfg.InvalidEnv != nil || !cfg.Traces.Enabled || !cfg.Traces.Content || !cfg.APIKeysEnabled {
			t.Errorf("%q: %v traces=%v content=%v keys=%v", v, cfg.InvalidEnv, cfg.Traces.Enabled, cfg.Traces.Content, cfg.APIKeysEnabled)
		}
	}
}

func TestLoad_AValueItCannotReadStopsTheGatewayInsteadOfBeingIgnored(t *testing.T) {
	for key, v := range map[string]string{
		"TIDE_GATEWAY_TRACES":                 "enabled",
		"TIDE_GATEWAY_WRITE_S":                "10m",
		"TIDE_GATEWAY_USER_RPS":               "lots",
		"TIDE_GATEWAY_PROVIDER_TIMEOUT_S":     "5min",
		"TIDE_GATEWAY_ALLOW_LOOPBACK":         "maybe",
		"TIDE_GATEWAY_QUOTA_FLUSH_INTERVAL_S": "2s",
		"TIDE_GATEWAY_GLOBAL_COST_PERIOD":     "weekly",
		"TIDE_GATEWAY_LOG_LEVEL":              "verbose",
	} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, v)
			if err := Load().InvalidEnv; err == nil || !strings.Contains(err.Error(), key) {
				t.Fatalf("%s=%q: %v", key, v, err)
			}
		})
	}
}

func TestLoad_ASwitchThatOpensTheGatewayTakesOnlyOne(t *testing.T) {
	for _, key := range []string{"TIDE_GATEWAY_AUTH_DISABLED", "TIDE_GATEWAY_METRICS_PUBLIC", "TIDE_GATEWAY_PPROF", "TIDE_GATEWAY_TRUST_PROXY_HEADERS"} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, "true")
			cfg := Load()
			if cfg.InvalidEnv == nil || cfg.AuthDisabled || cfg.MetricsPublic || cfg.PProfEnabled || cfg.TrustProxyHeaders {
				t.Fatalf("%s=true must stop the gateway and turn nothing on: %v", key, cfg.InvalidEnv)
			}
		})
	}
}
