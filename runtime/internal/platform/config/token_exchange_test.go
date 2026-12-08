package config_test

import (
	"strings"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/platform/config"
)

func exchangeConfig() config.Config {
	cfg := config.Defaults()
	cfg.Auth.Enabled = true
	cfg.Auth.Issuers = []config.TrustedIssuer{hostIssuer()}
	cfg.Auth.TokenExchange.Enabled = true
	cfg.Auth.TokenExchange.Issuer = "https://runtime.example.com"
	cfg.Auth.TokenExchange.Clients = []config.ExchangeClient{{
		ID: "myapp-backend", SecretSHA256: strings.Repeat("ab", 32), Issuers: []string{"myapp"},
	}}
	return cfg
}

func TestConfig_TokenExchangeIsOffByDefaultAndShortLived(t *testing.T) {
	x := config.Defaults().Auth.TokenExchange
	if x.Enabled || x.TokenTTL != 10*time.Minute || x.Audience != "fluxrt" || x.KeyFile == "" {
		t.Fatalf("defaults: %+v", x)
	}
	cfg := exchangeConfig()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("a complete token exchange is valid: %v", err)
	}
}

func TestConfig_AnIncompleteTokenExchangeIsRefused(t *testing.T) {
	cases := map[string]func(*config.Config){
		"auth off":            func(c *config.Config) { c.Auth.Enabled = false },
		"no issuer":           func(c *config.Config) { c.Auth.TokenExchange.Issuer = "" },
		"the auth issuer":     func(c *config.Config) { c.Auth.Issuer = c.Auth.TokenExchange.Issuer },
		"a host issuer":       func(c *config.Config) { c.Auth.TokenExchange.Issuer = hostIssuer().Issuer },
		"no audience":         func(c *config.Config) { c.Auth.TokenExchange.Audience = "" },
		"no key file":         func(c *config.Config) { c.Auth.TokenExchange.KeyFile = "" },
		"no lifetime":         func(c *config.Config) { c.Auth.TokenExchange.TokenTTL = 0 },
		"long lifetime":       func(c *config.Config) { c.Auth.TokenExchange.TokenTTL = 2 * time.Hour },
		"no client":           func(c *config.Config) { c.Auth.TokenExchange.Clients = nil },
		"clear secret":        func(c *config.Config) { c.Auth.TokenExchange.Clients[0].SecretSHA256 = "secret" },
		"client of nothing":   func(c *config.Config) { c.Auth.TokenExchange.Clients[0].Issuers = nil },
		"unknown issuer":      func(c *config.Config) { c.Auth.TokenExchange.Clients[0].Issuers = []string{"other"} },
		"session-only issuer": func(c *config.Config) { c.Auth.Issuers[0].AllowedFor = nil },
		"same client twice": func(c *config.Config) {
			c.Auth.TokenExchange.Clients = append(c.Auth.TokenExchange.Clients, c.Auth.TokenExchange.Clients[0])
		},
	}
	for name, mutate := range cases {
		cfg := exchangeConfig()
		mutate(&cfg)
		if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "token_exchange") {
			t.Errorf("%s: want a token_exchange error, got %v", name, err)
		}
	}
}
