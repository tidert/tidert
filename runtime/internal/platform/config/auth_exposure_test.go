package config_test

import (
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/platform/config"
)

// A fresh daemon is not in dev mode: dev mode lets requests without a token
// through, so it must be asked for.
func TestConfig_DevModeIsOffByDefault(t *testing.T) {
	clearFluxRTEnv(t)
	cfg, err := config.Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Auth.DevMode {
		t.Fatal("auth.dev_mode is on by default")
	}
}

// A daemon that checks no token only listens on this machine: open to the
// network, anyone could act as any user.
func TestConfig_AnOpenDaemonOnlyListensOnThisMachine(t *testing.T) {
	cases := []struct {
		host    string
		enabled bool
		dev     bool
		wantErr bool
	}{
		{"127.0.0.1", false, false, false},
		{"localhost", false, true, false},
		{"::1", true, true, false},
		{"0.0.0.0", false, false, true},
		{"0.0.0.0", true, true, true},
		{"", false, false, true},
		{"10.0.0.5", true, true, true},
		{"0.0.0.0", true, false, false},
	}
	for _, c := range cases {
		cfg := config.Defaults()
		cfg.Server.Host = c.host
		cfg.Auth.Enabled = c.enabled
		cfg.Auth.DevMode = c.dev
		if c.enabled && !c.dev {
			cfg.Auth.JWKSURL = "https://auth.example.com/.well-known/jwks.json"
		}
		err := cfg.Validate()
		if (err != nil) != c.wantErr {
			t.Errorf("host=%q enabled=%v dev=%v: err=%v, want error=%v", c.host, c.enabled, c.dev, err, c.wantErr)
		}
		if err != nil && !strings.Contains(err.Error(), "server.host") {
			t.Errorf("the error must name server.host: %v", err)
		}
	}
}
