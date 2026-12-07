package app

import (
	"context"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/gateway/internal/config"
	"github.com/fluxrt/fluxrt/gateway/internal/db/dbtest"
)

func buildWith(t *testing.T, mutate func(*config.Config)) error {
	t.Helper()
	t.Setenv("FLUXRT_GATEWAY_DB_MAX_CONNS", "4")
	cfg := config.Load()
	cfg.DatabaseURL = dbtest.DSN(t)
	cfg.MasterKey = strings.Repeat("ab", 32)
	cfg.JWKSURL, cfg.AuthIssuers, cfg.AdminKey, cfg.AuthDisabled = "", "", "", false
	mutate(&cfg)
	a, err := Build(context.Background(), cfg)
	if a != nil {
		a.Close()
	}
	return err
}

func TestStartup_TheGatewayNeverStartsOpenByAccident(t *testing.T) {
	if err := buildWith(t, func(c *config.Config) { c.ListenAddr = ":8003" }); err == nil {
		t.Fatal("no admin key and no issuer: started with no authentication")
	}
	if err := buildWith(t, func(c *config.Config) { c.ListenAddr = "0.0.0.0:8003"; c.AuthDisabled = true }); err == nil {
		t.Fatal("authentication off on a network address: started")
	}
	if err := buildWith(t, func(c *config.Config) { c.ListenAddr = "127.0.0.1:8003"; c.AuthDisabled = true }); err != nil {
		t.Fatalf("authentication off on loopback is for development: %v", err)
	}
	if err := buildWith(t, func(c *config.Config) { c.ListenAddr = ":8003"; c.AdminKey = "short" }); err == nil {
		t.Fatal("a short admin key was accepted")
	}
	if err := buildWith(t, func(c *config.Config) { c.ListenAddr = ":8003"; c.AdminKey = strings.Repeat("k", 40) }); err != nil {
		t.Fatalf("an admin key alone is enough to start: %v", err)
	}
}

func TestAdminKey_OpensTheAdminAndNothingElse(t *testing.T) {
	key := strings.Repeat("k", 40)
	g := newGateway(t, func(c *config.Config) { c.AuthDisabled = false; c.AdminKey = key })
	if code, out := g.do("GET", "/admin/models", nil, bearer(key)...); code != 200 {
		t.Fatalf("the admin key reads the admin: %d %s", code, out)
	}
	if code, _ := g.do("GET", "/admin/models", nil); code != 401 {
		t.Fatalf("no token: %d", code)
	}
	if code, _ := g.do("GET", "/admin/models", nil, bearer(key+"x")...); code != 401 {
		t.Fatalf("a wrong key: %d", code)
	}
}
