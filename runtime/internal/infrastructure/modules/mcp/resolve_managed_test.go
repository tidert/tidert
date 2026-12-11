package mcp

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
	"github.com/tidert/tidert/runtime/internal/domain/tool"
	"github.com/tidert/tidert/runtime/internal/infrastructure/mcpservers"
	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
	"github.com/tidert/tidert/runtime/internal/transport/server/mcpoauth"
)

func newTestManagedStore(t *testing.T) *mcpservers.Store {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := gdb.AutoMigrate(&models.ManagedMCPServer{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	sealer, err := mcpoauth.NewSealer(filepath.Join(t.TempDir(), "test.key"))
	if err != nil {
		t.Fatalf("sealer: %v", err)
	}
	return mcpservers.NewStore(gdb, sealer)
}

func ctxForUser(userID string) context.Context {
	return tool.WithIdentity(context.Background(), tool.Identity{UserID: userID})
}

func TestResolveFromManaged_ResolvesOwnInstall(t *testing.T) {
	store := newTestManagedStore(t)
	if _, err := store.Install(context.Background(), "user-A", mcpservers.Spec{
		ServerID: "my-internal-tool", DisplayName: "Internal Tool", Source: "custom",
		Transport: "stdio", Command: "my-internal-mcp", Args: []string{"--serve"},
		Secrets: map[string]string{"API_TOKEN": "secret-abc"},
	}); err != nil {
		t.Fatalf("install: %v", err)
	}

	m := New()
	m.managed = store
	servers, _ := schema.NormalizeServers(map[string]any{"my-internal-tool": map[string]any{}})
	spec, ok := m.resolveServer(ctxForUser("user-A"), "my-internal-tool", servers["my-internal-tool"], false)
	if !ok {
		t.Fatal("bare ref to the caller's own managed install should resolve")
	}
	if spec.Command != "my-internal-mcp" || spec.Env["API_TOKEN"] != "secret-abc" {
		t.Fatalf("resolved spec missing command/secret: %+v", spec)
	}
}

// The whole point of Reveal being keyed by (userID, serverID): a bare
// reference in one user's session must never resolve to a DIFFERENT user's
// managed install, even when the ids collide exactly.
func TestResolveFromManaged_NeverCrossesUsers(t *testing.T) {
	store := newTestManagedStore(t)
	if _, err := store.Install(context.Background(), "user-A", mcpservers.Spec{
		ServerID: "shared-name", DisplayName: "A's server", Source: "custom",
		Transport: "stdio", Command: "user-a-binary",
		Secrets: map[string]string{"TOKEN": "user-a-secret"},
	}); err != nil {
		t.Fatalf("install: %v", err)
	}

	m := New()
	m.managed = store
	servers, _ := schema.NormalizeServers(map[string]any{"shared-name": map[string]any{}})

	if _, ok := m.resolveServer(ctxForUser("user-B"), "shared-name", servers["shared-name"], false); ok {
		t.Fatal("user-B must not resolve user-A's managed install")
	}
	if _, ok := m.resolveServer(context.Background(), "shared-name", servers["shared-name"], false); ok {
		t.Fatal("an unauthenticated caller must not resolve any managed install")
	}
}

// Explicit YAML config (the app author wrote command/url/transport
// themselves) must never be second-guessed against the vault, even if the
// same id happens to also be a managed install for that user.
func TestResolveFromManaged_ExplicitConfigWins(t *testing.T) {
	store := newTestManagedStore(t)
	if _, err := store.Install(context.Background(), "user-A", mcpservers.Spec{
		ServerID: "github", DisplayName: "GitHub", Source: "custom",
		Transport: "stdio", Command: "from-vault",
	}); err != nil {
		t.Fatalf("install: %v", err)
	}

	m := New()
	m.managed = store
	servers, _ := schema.NormalizeServers(map[string]any{
		"github": map[string]any{"command": "from-yaml", "args": []any{"--flag"}},
	})
	spec, ok := m.resolveServer(ctxForUser("user-A"), "github", servers["github"], false)
	if !ok || spec.Command != "from-yaml" {
		t.Fatalf("explicit YAML config should win over the vault: %+v", spec)
	}
}

// A managed install takes priority over the static catalog for the SAME id
// when the caller has one - a personally-connected credential is more
// likely to actually work than a catalog entry expecting a host env var.
func TestResolveFromManaged_WinsOverCatalog(t *testing.T) {
	store := newTestManagedStore(t)
	if _, err := store.Install(context.Background(), "user-A", mcpservers.Spec{
		ServerID: "github", DisplayName: "GitHub (mine)", Source: "hub",
		Transport: "stdio", Command: "npx", Args: []string{"-y", "@modelcontextprotocol/server-github"},
		Secrets: map[string]string{"GITHUB_PERSONAL_ACCESS_TOKEN": "real-user-token"},
	}); err != nil {
		t.Fatalf("install: %v", err)
	}

	m := New()
	m.managed = store
	servers, _ := schema.NormalizeServers(map[string]any{"github": map[string]any{}})
	spec, ok := m.resolveServer(ctxForUser("user-A"), "github", servers["github"], false)
	if !ok {
		t.Fatal("should resolve")
	}
	if spec.Env["GITHUB_PERSONAL_ACCESS_TOKEN"] != "real-user-token" {
		t.Fatalf("expected the user's own managed token, not a catalog env passthrough: %+v", spec.Env)
	}
}

// Nothing installed, no managed store, or an anonymous caller: catalog
// resolution must still work exactly as before this change.
func TestResolveFromManaged_FallsBackToCatalogWhenNoInstall(t *testing.T) {
	m := New()
	m.managed = newTestManagedStore(t) // wired, but nothing installed under this id
	servers, _ := schema.NormalizeServers(map[string]any{"sequential_thinking": map[string]any{}})
	spec, ok := m.resolveServer(ctxForUser("user-A"), "sequential_thinking", servers["sequential_thinking"], false)
	if !ok || spec.Command != "npx" {
		t.Fatalf("catalog fallback should still work: %+v", spec)
	}
}
