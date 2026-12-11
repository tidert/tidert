package rag

import (
	"context"
	"testing"

	"github.com/tidert/tidert/runtime/pkg/module"
)

// The hard multi-tenant guard: owner_scope is honored ONLY for a control-plane
// call (no app identity). An agent/app call can never target another workspace
// by passing owner_scope — it is dropped.
func TestTrustedScopeDropsOwnerScopeForAgents(t *testing.T) {
	// Daemon control-plane: no app identity → the requested workspace scope stands.
	ctl := context.Background()
	if got := trustedScope(ctl, "team:acme"); got != "team:acme" {
		t.Fatalf("control-plane call should honor owner_scope, got %q", got)
	}

	// Agent/app call: an app identity is present → owner_scope is dropped, so the
	// agent stays pinned to its own namespace and cannot reach team:acme.
	agent := module.WithAppID(context.Background(), "some-app")
	if got := trustedScope(agent, "team:acme"); got != "" {
		t.Fatalf("agent call must NOT honor owner_scope, got %q", got)
	}
}

// pageIDKey namespaces page chunk ids per document, so the same URL added twice
// (two documents) never collides on shared vector ids.
func TestPageIDKeyIsPerDocument(t *testing.T) {
	a := pageIDKey("docA", "https://x.com/p")
	b := pageIDKey("docB", "https://x.com/p")
	if a == b {
		t.Fatal("same page URL in two documents must produce different id keys")
	}
}
