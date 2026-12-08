package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/platform/config"
)

func TestExchangeAPIKey_ParsesIdentityAndCaches(t *testing.T) {
	calls := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/auth/keys/token" {
			t.Fatalf("unexpected path %q", r.URL.Path)
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["api_key"] != "dk_abc_123" {
			t.Fatalf("api_key = %q", body["api_key"])
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(apiKeyExchangeResponse{
			AccessToken: "jwt-does-not-matter-here",
			ExpiresIn:   3600,
			UserID:      "user-42",
			Email:       "dev@example.com",
			DisplayName: "Dev",
			Roles:       []string{"member"},
			Permissions: []string{"apps:invoke"},
		})
	}))
	defer ts.Close()

	d := &Daemon{cfg: &config.Config{Auth: config.Auth{ServiceURL: ts.URL}}}

	identity, err := d.exchangeAPIKey(context.Background(), "dk_abc_123")
	if err != nil {
		t.Fatalf("exchangeAPIKey: %v", err)
	}
	claims := identity.Claims
	if claims.UserID != "user-42" {
		t.Fatalf("UserID = %q", claims.UserID)
	}
	if claims.Email != "dev@example.com" || claims.Name != "Dev" {
		t.Fatalf("claims = %+v", claims)
	}
	if len(claims.Permissions) != 1 || claims.Permissions[0] != "apps:invoke" {
		t.Fatalf("Permissions = %+v", claims.Permissions)
	}
	if identity.GatewayToken != "jwt-does-not-matter-here" {
		t.Fatalf("GatewayToken = %q", identity.GatewayToken)
	}

	// Second call, same key: must be served from cache, not a second HTTP call.
	if _, err := d.exchangeAPIKey(context.Background(), "dk_abc_123"); err != nil {
		t.Fatalf("exchangeAPIKey (cached): %v", err)
	}
	if calls != 1 {
		t.Fatalf("exchange endpoint called %d times, want 1 (second call should hit the cache)", calls)
	}
}

func TestExchangeAPIKey_InvalidKeyPropagatesError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"detail":"Invalid API key"}`))
	}))
	defer ts.Close()

	d := &Daemon{cfg: &config.Config{Auth: config.Auth{ServiceURL: ts.URL}}}

	if _, err := d.exchangeAPIKey(context.Background(), "dk_bad_key"); err == nil {
		t.Fatal("expected an error for a rejected key")
	}
}

func TestExchangeAPIKey_ABusinessKeySentRawStaysLockedToItsAgent(t *testing.T) {
	payload, _ := json.Marshal(map[string]any{"token_use": "embed_user", "app": "ava", "owner": "owner-1", "embed_key": "k1", "connectors": "owner"})
	jwt := "eyJhbGciOiJSUzI1NiJ9." + base64.RawURLEncoding.EncodeToString(payload) + ".sig"
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(apiKeyExchangeResponse{AccessToken: jwt, ExpiresIn: 3600, UserID: "eu_visitor1"})
	}))
	defer ts.Close()
	d := &Daemon{cfg: &config.Config{Auth: config.Auth{ServiceURL: ts.URL}}}
	identity, err := d.exchangeAPIKey(context.Background(), "dk_shop_raw_lock")
	if err != nil {
		t.Fatal(err)
	}
	e := embedUserFromClaims(identity.Claims)
	if !e.valid() || e.App != "ava" || e.Owner != "owner-1" {
		t.Fatalf("the raw business key is a visitor of its one agent: %+v", e)
	}
	reached := false
	guard := embedUserGuard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached = true }))
	for _, path := range []string{"/api/company-profile", "/api/owner/alerts", "/api/identities", "/api/apps/fluxrt-code/sessions"} {
		reached = false
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, path, nil).WithContext(withClaims(context.Background(), identity.Claims))
		guard.ServeHTTP(rec, req)
		if reached || rec.Code != http.StatusForbidden {
			t.Fatalf("%s is refused to a raw business key: %d reached=%v", path, rec.Code, reached)
		}
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/apps/ava/sessions", nil).WithContext(withClaims(context.Background(), identity.Claims))
	guard.ServeHTTP(rec, req)
	if !reached {
		t.Fatalf("its own agent stays reachable: %d", rec.Code)
	}
}
