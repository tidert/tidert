package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/platform/config"
)

func hostIssuer() config.TrustedIssuer {
	return config.TrustedIssuer{
		ID:            "myapp",
		Issuer:        "https://project.supabase.co/auth/v1",
		JWKSURL:       "https://project.supabase.co/auth/v1/.well-known/jwks.json",
		Audience:      "authenticated",
		SubjectPrefix: "myapp:",
		TenantClaim:   "app_metadata.org_id",
		AllowedFor:    []string{"token_exchange"},
		Apps:          []string{"myapp-assistant"},
	}
}

func TestConfig_TrustedIssuersLoadFromYAML(t *testing.T) {
	clearFluxRTEnv(t)
	path := filepath.Join(t.TempDir(), "config.yaml")
	yaml := `
auth:
  enabled: true
  issuer: https://auth.example.com
  issuers:
    - id: myapp
      issuer: https://project.supabase.co/auth/v1
      jwks_url: https://project.supabase.co/auth/v1/.well-known/jwks.json
      audience: authenticated
      subject_prefix: "myapp:"
      tenant_claim: app_metadata.org_id
      allowed_for: [token_exchange]
      apps: [myapp-assistant]
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(cfg.Auth.Issuers) != 1 {
		t.Fatalf("one trusted issuer loaded, got %d", len(cfg.Auth.Issuers))
	}
	got := cfg.Auth.Issuers[0]
	want := hostIssuer()
	if got.ID != want.ID || got.Issuer != want.Issuer || got.JWKSURL != want.JWKSURL || got.Audience != want.Audience ||
		got.SubjectPrefix != want.SubjectPrefix || got.TenantClaim != want.TenantClaim ||
		len(got.AllowedFor) != 1 || got.AllowedFor[0] != "token_exchange" {
		t.Fatalf("issuer loaded as %+v", got)
	}
}

// A host issuer's users must never be confused with the daemon's own users or
// with another host's: each one is namespaced, verifiable and used on purpose.
func TestConfig_ATrustedIssuerIsNamespacedAndVerifiable(t *testing.T) {
	cases := map[string]func(*config.TrustedIssuer){
		"no id":                func(i *config.TrustedIssuer) { i.ID = "" },
		"no issuer":            func(i *config.TrustedIssuer) { i.Issuer = "" },
		"no jwks_url":          func(i *config.TrustedIssuer) { i.JWKSURL = "" },
		"no subject_prefix":    func(i *config.TrustedIssuer) { i.SubjectPrefix = "" },
		"prefix without colon": func(i *config.TrustedIssuer) { i.SubjectPrefix = "myapp" },
		"prefix with a path":   func(i *config.TrustedIssuer) { i.SubjectPrefix = "../x:" },
		"no app":               func(i *config.TrustedIssuer) { i.Apps = nil },
		"unknown use":          func(i *config.TrustedIssuer) { i.AllowedFor = []string{"everything"} },
		"plain http jwks":      func(i *config.TrustedIssuer) { i.JWKSURL = "http://project.supabase.co/jwks.json" },
		"http jwks on a lan":   func(i *config.TrustedIssuer) { i.JWKSURL = "http://192.168.1.20:3000/jwks.json" },
		"http jwks look-alike": func(i *config.TrustedIssuer) { i.JWKSURL = "http://localhost.example.com/jwks.json" },
	}
	for name, mutate := range cases {
		cfg := config.Defaults()
		cfg.Server.Host = "127.0.0.1"
		cfg.Auth.Enabled = true
		cfg.Auth.Issuer = "https://auth.example.com"
		issuer := hostIssuer()
		mutate(&issuer)
		cfg.Auth.Issuers = []config.TrustedIssuer{issuer}
		err := cfg.Validate()
		if err == nil || !strings.Contains(err.Error(), "auth.issuers") {
			t.Errorf("%s: want an auth.issuers error, got %v", name, err)
		}
	}

	cfg := config.Defaults()
	cfg.Server.Host = "127.0.0.1"
	cfg.Auth.Enabled = true
	cfg.Auth.Issuer = "https://auth.example.com"
	twin := hostIssuer()
	twin.ID = "other"
	twin.Issuer = "https://other.example.com"
	cfg.Auth.Issuers = []config.TrustedIssuer{hostIssuer(), twin}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "subject_prefix") {
		t.Errorf("two issuers cannot share a subject prefix: %v", err)
	}

	cfg.Auth.Issuers = []config.TrustedIssuer{hostIssuer()}
	if err := cfg.Validate(); err != nil {
		t.Errorf("a complete host issuer is valid: %v", err)
	}

	// An identity provider run on this machine (a local trial) may serve its keys over plain http.
	for _, local := range []string{"http://127.0.0.1:3000/.well-known/jwks.json", "http://localhost:3000/jwks.json", "http://[::1]:3000/jwks.json"} {
		issuer := hostIssuer()
		issuer.JWKSURL = local
		cfg.Auth.Issuers = []config.TrustedIssuer{issuer}
		if err := cfg.Validate(); err != nil {
			t.Errorf("%s: keys served on this machine are allowed over http: %v", local, err)
		}
	}
}

// A daemon can trust only host issuers, without an issuer of its own.
func TestConfig_TrustedIssuersAloneAreATokenSource(t *testing.T) {
	cfg := config.Defaults()
	cfg.Server.Host = "0.0.0.0"
	cfg.Auth.Enabled = true
	cfg.Auth.Issuers = []config.TrustedIssuer{hostIssuer()}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("trusted issuers are a token source: %v", err)
	}
}
