//go:build integration

// Integration tests for the new ListActiveForProvider + plan-aware
// fallback. Spins up a real Postgres via testcontainers, applies the
// embedded migrations, seeds a realistic scenario (multiple
// credentials per provider with different categories, multiple plans
// with various allowed_categories shapes), and verifies the routing
// invariants hold.
//
// Run with:
//
//   go test -tags=integration -v ./internal/credentials/ -run TestIntegration -timeout 5m
//
// Requires Docker.

package credentials_test

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/gateway/internal/categories"
	"github.com/fluxrt/fluxrt/gateway/internal/credentials"
	"github.com/fluxrt/fluxrt/gateway/internal/db"
	"github.com/fluxrt/fluxrt/gateway/internal/db/dbtest"
)

// ── Container setup ────────────────────────────────────────────────

type testFixture struct {
	ctx    context.Context
	t      *testing.T
	pool   *db.Pool
	cipher *credentials.Cipher
	creds  *credentials.Repo
	cats   *categories.Store
}

func newFixture(t *testing.T) *testFixture {
	t.Helper()
	ctx := context.Background()

	pool, _ := dbtest.Open(t)

	// Random 32-byte master key for AES-GCM credential encryption.
	masterRaw := make([]byte, 32)
	_, _ = rand.Read(masterRaw)
	masterB64 := base64.RawURLEncoding.EncodeToString(masterRaw)
	cipher, err := credentials.NewCipher(masterB64)
	if err != nil {
		t.Fatalf("cipher: %v", err)
	}

	repo := credentials.NewRepo(pool, cipher, 1*time.Second)
	cats := categories.New(pool)

	return &testFixture{ctx: ctx, t: t, pool: pool, cipher: cipher, creds: repo, cats: cats}
}

// bootstrapSchema mirrors the alembic-managed schema fluxrt-bridge
// ships in prod. Tests need it because the gateway-go embedded
// migrations only patch / extend the base schema, never create it.

// ── Seed helpers ───────────────────────────────────────────────────

func (f *testFixture) seedProvider(slug, name string) {
	f.t.Helper()
	_, err := f.pool.Exec(f.ctx, `
		INSERT INTO gateway_providers (slug, name, base_url, auth_type, compat)
		VALUES ($1, $2, '', 'api_key', 'openai')
		ON CONFLICT (slug) DO NOTHING
	`, slug, name)
	if err != nil {
		f.t.Fatalf("seed provider %q: %v", slug, err)
	}
}

func (f *testFixture) seedCategory(slug, name string) {
	f.t.Helper()
	_, err := f.pool.Exec(f.ctx, `
		INSERT INTO gateway_credential_categories (slug, name, description, display_order, fails_before_block, default_cooldown_s, max_attempts, auto_race)
		VALUES ($1, $2, '', 100, 3, 30, 3, false)
		ON CONFLICT (slug) DO NOTHING
	`, slug, name)
	if err != nil {
		f.t.Fatalf("seed cat %q: %v", slug, err)
	}
}

func (f *testFixture) seedCredential(provider, label, category string) string {
	f.t.Helper()
	payload := map[string]string{"api_key": fmt.Sprintf("fake-%s-%s", provider, label)}
	plaintext, _ := json.Marshal(payload)
	encrypted, err := f.cipher.Encrypt(string(plaintext))
	if err != nil {
		f.t.Fatalf("encrypt: %v", err)
	}
	var id string
	var catParam any
	if category == "" {
		catParam = nil
	} else {
		catParam = category
	}
	err = f.pool.QueryRow(f.ctx, `
		INSERT INTO gateway_credentials (provider_slug, label, encrypted_value, status, category)
		VALUES ($1, $2, $3, 'active', $4)
		RETURNING id::text
	`, provider, label, encrypted, catParam).Scan(&id)
	if err != nil {
		f.t.Fatalf("seed cred %q: %v", label, err)
	}
	return id
}

func (f *testFixture) seedPlan(id, name string, allowed []string) {
	f.t.Helper()
	var allowedArg any
	if allowed == nil {
		allowedArg = nil
	} else {
		allowedArg = allowed
	}
	_, err := f.pool.Exec(f.ctx, `
		INSERT INTO gateway_plans (id, name, description, is_default, quota_def, allowed_categories, created_at, updated_at)
		VALUES ($1, $2, '', false, '{}'::jsonb, $3, NOW(), NOW())
		ON CONFLICT (id) DO UPDATE SET allowed_categories = EXCLUDED.allowed_categories, updated_at = NOW()
	`, id, name, allowedArg)
	if err != nil {
		f.t.Fatalf("seed plan %q: %v", id, err)
	}
}

// ── Test cases ─────────────────────────────────────────────────────

func TestIntegration_ListActiveForProvider_ReturnsAllCategoriesUnordered(t *testing.T) {
	f := newFixture(t)
	f.seedProvider("xiaomi-mimo", "Xiaomi")
	f.seedCategory("boris", "Boris tier")
	f.seedCategory("enterprise", "Enterprise tier")

	idBoris := f.seedCredential("xiaomi-mimo", "Xiaomi-Boris", "boris")
	idProd := f.seedCredential("xiaomi-mimo", "Production", "enterprise")
	idUncat := f.seedCredential("xiaomi-mimo", "Stale", "")

	got, err := f.creds.ListActiveForProvider(f.ctx, "xiaomi-mimo")
	if err != nil {
		t.Fatalf("ListActiveForProvider: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("expected 3 active credentials, got %d", len(got))
	}
	ids := map[string]bool{}
	cats := map[string]string{}
	for _, c := range got {
		ids[c.CredentialID] = true
		cats[c.CredentialID] = c.Category
	}
	for _, want := range []string{idBoris, idProd, idUncat} {
		if !ids[want] {
			t.Errorf("missing credential %s in result", want)
		}
	}
	if cats[idBoris] != "boris" {
		t.Errorf("expected category=boris for idBoris, got %q", cats[idBoris])
	}
	if cats[idProd] != "enterprise" {
		t.Errorf("expected category=enterprise for idProd, got %q", cats[idProd])
	}
	if cats[idUncat] != "" {
		t.Errorf("expected category=empty for idUncat (NULL in DB), got %q", cats[idUncat])
	}
}

func TestIntegration_ListActiveForProvider_SkipsDisabled(t *testing.T) {
	f := newFixture(t)
	f.seedProvider("opencode", "OpenCode")
	f.seedCategory("boris", "Boris")
	idActive := f.seedCredential("opencode", "OpenCode-Boris", "boris")

	// Insert a DISABLED credential.
	plaintext := []byte(`{"api_key":"fake-disabled"}`)
	encrypted, _ := f.cipher.Encrypt(string(plaintext))
	_, _ = f.pool.Exec(f.ctx, `
		INSERT INTO gateway_credentials (provider_slug, label, encrypted_value, status, category)
		VALUES ('opencode', 'Disabled', $1, 'disabled', 'boris')
	`, encrypted)

	got, err := f.creds.ListActiveForProvider(f.ctx, "opencode")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("expected 1 active credential, got %d (disabled must be skipped)", len(got))
	}
	if got[0].CredentialID != idActive {
		t.Errorf("expected the active one, got %s", got[0].CredentialID)
	}
}

func TestIntegration_ListActiveForProvider_EmptyForUnknownProvider(t *testing.T) {
	f := newFixture(t)
	got, err := f.creds.ListActiveForProvider(f.ctx, "nonexistent-provider")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected 0 credentials for nonexistent provider, got %d", len(got))
	}
}

func TestIntegration_CategoriesStore_BorisOnlyAllowlist(t *testing.T) {
	// The full pipeline: seed providers/categories/credentials/plans,
	// hydrate the categories store, and verify IsPlanAllowed agrees
	// with FilterByCategory's expected semantics for the user's prod
	// scenario.
	f := newFixture(t)
	f.seedProvider("xiaomi-mimo", "Xiaomi")
	f.seedCategory("boris", "Boris tier")
	f.seedCategory("enterprise", "Enterprise tier")
	idBoris := f.seedCredential("xiaomi-mimo", "Xiaomi-Boris", "boris")
	idProd := f.seedCredential("xiaomi-mimo", "Production", "enterprise")
	idUncat := f.seedCredential("xiaomi-mimo", "Catch-all", "")
	f.seedPlan("boris-plan", "Boris Plan", []string{"boris"})

	if err := f.cats.Hydrate(f.ctx); err != nil {
		t.Fatalf("hydrate: %v", err)
	}

	if !f.cats.IsPlanAllowed("boris-plan", idBoris) {
		t.Errorf("boris-plan must allow Xiaomi-Boris")
	}
	if f.cats.IsPlanAllowed("boris-plan", idProd) {
		t.Errorf("boris-plan must NOT allow Production (category=enterprise)")
	}
	if f.cats.IsPlanAllowed("boris-plan", idUncat) {
		t.Errorf("boris-plan must NOT allow uncategorized credentials (NULL excluded by ANY array)")
	}
}

func TestIntegration_CategoriesStore_NullAllowlistAllowsAll(t *testing.T) {
	// allowed_categories=NULL = legacy unrestricted. Every credential
	// reachable, including uncategorized ones.
	f := newFixture(t)
	f.seedProvider("xiaomi-mimo", "Xiaomi")
	f.seedCategory("boris", "Boris tier")
	idBoris := f.seedCredential("xiaomi-mimo", "Xiaomi-Boris", "boris")
	idUncat := f.seedCredential("xiaomi-mimo", "Catch-all", "")
	f.seedPlan("free-legacy", "Legacy Free Plan", nil)

	if err := f.cats.Hydrate(f.ctx); err != nil {
		t.Fatalf("hydrate: %v", err)
	}

	if !f.cats.IsPlanAllowed("free-legacy", idBoris) {
		t.Errorf("NULL allowlist must allow boris-tagged credential")
	}
	if !f.cats.IsPlanAllowed("free-legacy", idUncat) {
		t.Errorf("NULL allowlist must allow uncategorized credential")
	}
}

func TestIntegration_CategoriesStore_EmptyAllowlistAllowsNothing(t *testing.T) {
	// allowed_categories=[] = explicitly locked plan. NO credential reachable.
	f := newFixture(t)
	f.seedProvider("xiaomi-mimo", "Xiaomi")
	f.seedCategory("boris", "Boris tier")
	idBoris := f.seedCredential("xiaomi-mimo", "Xiaomi-Boris", "boris")
	f.seedPlan("locked", "Locked Plan", []string{})

	if err := f.cats.Hydrate(f.ctx); err != nil {
		t.Fatalf("hydrate: %v", err)
	}

	if f.cats.IsPlanAllowed("locked", idBoris) {
		t.Errorf("locked plan (allowed_categories=[]) must reject EVERY credential, including boris-tagged")
	}
}

func TestIntegration_CategoriesStore_LiveRebuildOnPlanChange(t *testing.T) {
	// Simulate the cluster_sync flow: change a plan's allowed_categories
	// in DB, call RebuildPlanAllowed, verify IsPlanAllowed reflects the
	// new state.
	f := newFixture(t)
	f.seedProvider("xiaomi-mimo", "Xiaomi")
	f.seedCategory("boris", "Boris")
	f.seedCategory("enterprise", "Enterprise")
	idBoris := f.seedCredential("xiaomi-mimo", "Xiaomi-Boris", "boris")
	idProd := f.seedCredential("xiaomi-mimo", "Production", "enterprise")

	// Start as boris-only.
	f.seedPlan("toggle-plan", "Toggle", []string{"boris"})
	if err := f.cats.Hydrate(f.ctx); err != nil {
		t.Fatalf("hydrate: %v", err)
	}
	if !f.cats.IsPlanAllowed("toggle-plan", idBoris) {
		t.Fatalf("boris-tagged credential should be allowed initially")
	}
	if f.cats.IsPlanAllowed("toggle-plan", idProd) {
		t.Fatalf("enterprise-tagged should NOT be allowed initially")
	}

	// Flip to enterprise-only.
	f.seedPlan("toggle-plan", "Toggle", []string{"enterprise"})
	if err := f.cats.RebuildPlanAllowed(f.ctx, "toggle-plan"); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if f.cats.IsPlanAllowed("toggle-plan", idBoris) {
		t.Errorf("after flip: boris-tagged must NOT be allowed")
	}
	if !f.cats.IsPlanAllowed("toggle-plan", idProd) {
		t.Errorf("after flip: enterprise-tagged must be allowed")
	}

	// Flip to multi-tier.
	f.seedPlan("toggle-plan", "Toggle", []string{"boris", "enterprise"})
	if err := f.cats.RebuildPlanAllowed(f.ctx, "toggle-plan"); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if !f.cats.IsPlanAllowed("toggle-plan", idBoris) || !f.cats.IsPlanAllowed("toggle-plan", idProd) {
		t.Errorf("multi-tier plan must allow both")
	}

	// Flip to locked.
	f.seedPlan("toggle-plan", "Toggle", []string{})
	if err := f.cats.RebuildPlanAllowed(f.ctx, "toggle-plan"); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if f.cats.IsPlanAllowed("toggle-plan", idBoris) || f.cats.IsPlanAllowed("toggle-plan", idProd) {
		t.Errorf("locked plan must reject both")
	}
}
