package config_test

import (
	"strings"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/platform/config"
)

func gatewayTokensConfig() config.Config {
	cfg := exchangeConfig()
	cfg.Auth.GatewayTokens.Enabled = true
	cfg.Auth.GatewayTokens.Issuer = cfg.Auth.TokenExchange.Issuer
	return cfg
}

func TestConfig_GatewayTokensAreOffByDefaultAndShareTheDaemonsKey(t *testing.T) {
	d := config.Defaults()
	g := d.Auth.GatewayTokens
	if g.Enabled || g.TokenTTL != 10*time.Minute || g.Audience != "runtime-gateway" || g.KeyFile != d.Auth.TokenExchange.KeyFile {
		t.Fatalf("defaults: %+v", g)
	}
	cfg := gatewayTokensConfig()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("gateway tokens beside the token exchange are valid: %v", err)
	}
	alone := config.Defaults()
	alone.Auth.GatewayTokens.Enabled = true
	alone.Auth.GatewayTokens.Issuer = "https://runtime.example.com"
	if err := alone.Validate(); err != nil {
		t.Fatalf("gateway tokens need no runtime auth: %v", err)
	}
}

func TestConfig_UnsafeGatewayTokensAreRefused(t *testing.T) {
	cases := map[string]func(*config.Config){
		"no issuer": func(c *config.Config) { c.Auth.GatewayTokens.Issuer = "" },
		"the auth issuer": func(c *config.Config) {
			c.Auth.Issuer = "https://auth.example.com"
			c.Auth.GatewayTokens.Issuer = c.Auth.Issuer
		},
		"a host issuer":          func(c *config.Config) { c.Auth.GatewayTokens.Issuer = hostIssuer().Issuer },
		"no audience":            func(c *config.Config) { c.Auth.GatewayTokens.Audience = "" },
		"the runtime's audience": func(c *config.Config) { c.Auth.GatewayTokens.Audience = c.Auth.TokenExchange.Audience },
		"no key file":            func(c *config.Config) { c.Auth.GatewayTokens.KeyFile = "" },
		"no lifetime":            func(c *config.Config) { c.Auth.GatewayTokens.TokenTTL = 0 },
		"long lifetime":          func(c *config.Config) { c.Auth.GatewayTokens.TokenTTL = 2 * time.Hour },
	}
	for name, mutate := range cases {
		cfg := gatewayTokensConfig()
		mutate(&cfg)
		if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "gateway_tokens") {
			t.Errorf("%s: want a gateway_tokens error, got %v", name, err)
		}
	}
}
