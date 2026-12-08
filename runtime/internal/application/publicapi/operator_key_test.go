package publicapi

import (
	"context"
	"errors"
	"testing"
)

// `fluxrtd key create --agent shop-assistant`: the key works at once, for
// those agents only.
func TestCreateOperatorKey_AKeyThatWorksForItsAgents(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	raw, err := s.CreateOperatorKey(ctx, []string{"shop-assistant", " ", "shop-assistant"}, "")
	if err != nil {
		t.Fatal(err)
	}
	p, kind, err := s.ResolveKey(ctx, raw)
	if err != nil {
		t.Fatalf("the new key must resolve at once (an enabled project): %v", err)
	}
	if kind != KeySecret || !p.Enabled || p.OwnerScope != OperatorScope {
		t.Fatalf("kind=%s enabled=%v owner=%s", kind, p.Enabled, p.OwnerScope)
	}
	if got := AgentsOf(p); len(got) != 1 || got[0] != "shop-assistant" {
		t.Fatalf("the key must reach exactly its agents, got %v", got)
	}
	if p.Name != "shop-assistant" {
		t.Fatalf("a project with no name is named after its agents, got %q", p.Name)
	}

	if _, err := s.CreateOperatorKey(ctx, []string{" "}, "x"); !errors.Is(err, ErrBadInput) {
		t.Fatalf("a key for no agent must be refused, got %v", err)
	}
}
