package mcpoauth

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
)

func TestHostToken_BelongsToOneUserOneAppAndOneServer(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cfg := &schema.MCPAuthConfig{Type: schema.MCPAuthHostToken, Provider: "github"}
	s.SetServerAuthLookup(func(string, string) *schema.MCPAuthConfig { return cfg })
	key := s.ProviderKeyResolved(ctx, cfg, "app", "host")
	if err := s.SetManual(ctx, "anna", key, &Token{AccessToken: "TOK", ExpiresAt: time.Now().Add(time.Hour).Unix()}); err != nil {
		t.Fatal(err)
	}

	ac, challenge, err := s.ResolveAuth(ctx, "anna", "app", "mcp", "mcp_host__read")
	if err != nil || challenge != nil || ac == nil || ac.Token != "TOK" {
		t.Fatalf("the deposited token is used: %+v %+v %v", ac, challenge, err)
	}
	if ac := s.ListingAuthContext(ctx, cfg, "anna", "app", "host"); ac == nil || ac.Token != "TOK" {
		t.Fatalf("and lists the tools: %+v", ac)
	}
	for _, c := range []struct{ user, app, tool string }{
		{"bob", "app", "mcp_host__read"}, {"anna", "other", "mcp_host__read"}, {"anna", "app", "mcp_elsewhere__read"},
	} {
		if ac, _, err := s.ResolveAuth(ctx, c.user, c.app, "mcp", c.tool); ac != nil || !errors.Is(err, ErrHostTokenNeeded) {
			t.Errorf("%+v got a token it was not given: %+v %v", c, ac, err)
		}
	}
	if tok, _ := s.GetToken(ctx, "anna", "github"); tok != nil {
		t.Error("a deposited token is not filed under a provider shared with other apps")
	}

	if err := s.Revoke(ctx, cfg, "anna", "app", "host"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ResolveAuth(ctx, "anna", "app", "mcp", "mcp_host__read"); !errors.Is(err, ErrHostTokenNeeded) {
		t.Errorf("a removed token is gone: %v", err)
	}
}

func TestHostToken_AnExpiredOneIsNotUsed(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cfg := &schema.MCPAuthConfig{Type: schema.MCPAuthHostToken}
	if err := s.SetManual(ctx, "anna", s.ProviderKeyResolved(ctx, cfg, "app", "host"), &Token{AccessToken: "TOK", ExpiresAt: time.Now().Add(-time.Second).Unix()}); err != nil {
		t.Fatal(err)
	}
	if ac := s.ListingAuthContext(ctx, cfg, "anna", "app", "host"); ac != nil {
		t.Fatalf("expired token used: %+v", ac)
	}
}
