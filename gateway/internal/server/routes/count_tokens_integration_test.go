//go:build integration

package routes

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/gateway/internal/bulkhead"
	"github.com/fluxrt/fluxrt/gateway/internal/credentials"
	"github.com/fluxrt/fluxrt/gateway/internal/db"
	"github.com/fluxrt/fluxrt/gateway/internal/db/dbtest"
	"github.com/fluxrt/fluxrt/gateway/internal/models"
	"github.com/fluxrt/fluxrt/gateway/internal/ratelimit"
)

type ctFixture struct {
	ctx   context.Context
	t     *testing.T
	pool  *db.Pool
	crypt *credentials.Cipher
	creds *credentials.Repo
	mdl   *models.Repo
}

func newCTFixture(t *testing.T) *ctFixture {
	t.Helper()
	ctx := context.Background()

	pool, _ := dbtest.Open(t)

	masterRaw := make([]byte, 32)
	_, _ = rand.Read(masterRaw)
	masterB64 := base64.RawURLEncoding.EncodeToString(masterRaw)
	cipher, err := credentials.NewCipher(masterB64)
	if err != nil {
		t.Fatalf("cipher: %v", err)
	}

	repo := credentials.NewRepo(pool, cipher, 1*time.Second)
	mdl := models.NewRepo(pool, 1*time.Second)
	return &ctFixture{ctx: ctx, t: t, pool: pool, crypt: cipher, creds: repo, mdl: mdl}
}

func (f *ctFixture) seedProvider(slug, compat string) {
	f.t.Helper()
	_, err := f.pool.Exec(f.ctx, `
		INSERT INTO gateway_providers (slug, name, base_url, auth_type, compat)
		VALUES ($1, $1, '', 'api_key', $2)
		ON CONFLICT (slug) DO NOTHING
	`, slug, compat)
	if err != nil {
		f.t.Fatalf("seed provider %q: %v", slug, err)
	}
}

func (f *ctFixture) seedCredential(provider, apiKey string) string {
	f.t.Helper()
	payload, _ := json.Marshal(map[string]string{"api_key": apiKey})
	encrypted, err := f.crypt.Encrypt(string(payload))
	if err != nil {
		f.t.Fatalf("encrypt: %v", err)
	}
	var id string
	err = f.pool.QueryRow(f.ctx, `
		INSERT INTO gateway_credentials (provider_slug, label, encrypted_value, status)
		VALUES ($1, 'test', $2, 'active')
		RETURNING id::text
	`, provider, encrypted).Scan(&id)
	if err != nil {
		f.t.Fatalf("seed cred: %v", err)
	}
	return id
}

func (f *ctFixture) seedRoute(alias, credentialID, realModelID, baseURL string) {
	f.t.Helper()
	if _, err := f.pool.Exec(f.ctx, `
		INSERT INTO gateway_models (alias, provider_slug, real_model_id)
		SELECT $1, provider_slug, $3 FROM gateway_credentials WHERE id = $2
		ON CONFLICT (alias) DO NOTHING
	`, alias, credentialID, realModelID); err != nil {
		f.t.Fatalf("seed route model: %v", err)
	}
	_, err := f.pool.Exec(f.ctx, `
		INSERT INTO gateway_routes (model_alias, credential_id, real_model_id, base_url, priority, provider_slug, compat)
		SELECT $1, $2, $3, $4, 0, c.provider_slug, p.compat
		FROM gateway_credentials c JOIN gateway_providers p ON p.slug = c.provider_slug
		WHERE c.id = $2
	`, alias, credentialID, realModelID, baseURL)
	if err != nil {
		f.t.Fatalf("seed route: %v", err)
	}
}

func (f *ctFixture) seedModel(alias, providerSlug, realModelID string) {
	f.t.Helper()
	_, err := f.pool.Exec(f.ctx, `
		INSERT INTO gateway_models (alias, provider_slug, real_model_id)
		VALUES ($1, $2, $3)
	`, alias, providerSlug, realModelID)
	if err != nil {
		f.t.Fatalf("seed model: %v", err)
	}
}

func newCTHandler(creds *credentials.Repo, mdl *models.Repo) *CountTokensHandler {
	return &CountTokensHandler{
		Credentials: creds,
		Models:      mdl,
		HTTP:        &http.Client{Timeout: 5 * time.Second},
		Bulkhead:    bulkhead.New(10, 3*time.Second),
		RPS:         ratelimit.New(1000, 1000),
	}
}

func doCountTokens(t *testing.T, h *CountTokensHandler, body countTokensRequest) (int, countTokensResponse) {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/v1/count_tokens", bytes.NewReader(raw))
	w := httptest.NewRecorder()
	h.CountTokens(w, req)
	var out countTokensResponse
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func TestIntegration_CountTokens_ResolvesAliasAndCallsAnthropic(t *testing.T) {
	var gotPath, gotAPIKey, gotVersion string
	var gotModel string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAPIKey = r.Header.Get("x-api-key")
		gotVersion = r.Header.Get("anthropic-version")
		var reqBody struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&reqBody)
		gotModel = reqBody.Model
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(`{"input_tokens": 42}`))
	}))
	defer upstream.Close()

	f := newCTFixture(t)
	f.seedProvider("anthropic", "anthropic")
	credID := f.seedCredential("anthropic", "sk-real-test-key")
	f.seedRoute("fluxrt-claude-alias", credID, "claude-real-model-id", upstream.URL)

	h := newCTHandler(f.creds, f.mdl)
	code, out := doCountTokens(t, h, countTokensRequest{
		Alias:    "fluxrt-claude-alias",
		Provider: "anthropic",
		Text:     "hello world",
	})

	if code != http.StatusOK {
		t.Fatalf("expected 200, got %d", code)
	}
	if out.Tokens != 42 {
		t.Errorf("expected tokens=42, got %d", out.Tokens)
	}
	if gotPath != "/v1/messages/count_tokens" {
		t.Errorf("expected /v1/messages/count_tokens, got %q", gotPath)
	}
	if gotAPIKey != "sk-real-test-key" {
		t.Errorf("expected the resolved credential's real key, got %q", gotAPIKey)
	}
	if gotVersion != "2023-06-01" {
		t.Errorf("expected anthropic-version header, got %q", gotVersion)
	}
	if gotModel != "claude-real-model-id" {
		t.Errorf("expected the route's real_model_id, not the alias, got %q", gotModel)
	}
}

func TestIntegration_CountTokens_UnsupportedCompatReturns501(t *testing.T) {
	f := newCTFixture(t)
	f.seedProvider("some-self-hosted", "openai_compat")
	credID := f.seedCredential("some-self-hosted", "sk-whatever")
	f.seedRoute("local-vllm-alias", credID, "some-local-model", "")

	h := newCTHandler(f.creds, f.mdl)
	code, _ := doCountTokens(t, h, countTokensRequest{
		Alias:    "local-vllm-alias",
		Provider: "some-self-hosted",
		Text:     "hello",
	})
	if code != http.StatusNotImplemented {
		t.Fatalf("expected 501 for a compat with no live count_tokens, got %d", code)
	}
}

func TestIntegration_CountTokens_UnknownAliasReturns404(t *testing.T) {
	f := newCTFixture(t)
	h := newCTHandler(f.creds, f.mdl)
	code, _ := doCountTokens(t, h, countTokensRequest{
		Alias:    "totally-unknown-alias",
		Provider: "anthropic",
		Text:     "hello",
	})
	if code != http.StatusNotFound {
		t.Fatalf("expected 404 for an alias with no route and no default credential, got %d", code)
	}
}

func TestIntegration_CountTokens_CatalogModelWithNoRoute_UsesCatalogProviderNotCallerProvider(t *testing.T) {
	f := newCTFixture(t)
	f.seedProvider("anthropic", "anthropic")
	f.seedProvider("openai", "openai")
	f.seedCredential("openai", "sk-wrong-openai-key")
	f.seedCredential("anthropic", "sk-default-anthropic-key")
	f.seedModel("claude-sonnet-5", "anthropic", "claude-real-model-id")

	providerFallback := "openai"
	if m, err := f.mdl.Get(f.ctx, "claude-sonnet-5"); err == nil {
		providerFallback = m.ProviderSlug
	}
	if providerFallback != "anthropic" {
		t.Fatalf("catalog lookup should have returned anthropic, got %q", providerFallback)
	}

	resolved, err := f.creds.ResolveForProvider(f.ctx, "claude-sonnet-5", providerFallback)
	if err != nil {
		t.Fatalf("ResolveForProvider: %v", err)
	}
	if resolved.ProviderSlug != "anthropic" {
		t.Errorf("expected anthropic, got %q (would have called the wrong provider's endpoint)", resolved.ProviderSlug)
	}
	if resolved.APIKey != "sk-default-anthropic-key" {
		t.Errorf("expected the anthropic default credential's key, got %q", resolved.APIKey)
	}
}
