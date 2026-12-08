package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/platform/config"
)

func clearGatewayAccessCache() {
	gatewayAccessCache.Range(func(k, _ any) bool {
		gatewayAccessCache.Delete(k)
		return true
	})
}

func TestResolveGatewayJWT_NoImpersonationUnchanged(t *testing.T) {
	clearGatewayAccessCache()
	d := &Daemon{cfg: &config.Config{}}
	req := httptest.NewRequest(http.MethodPost, "/x", nil)
	req.Header.Set("Authorization", "Bearer user-tok")
	req = req.WithContext(withUserID(req.Context(), "bob"))
	if got := d.resolveGatewayJWT(req); got != "user-tok" {
		t.Fatalf("got %q, want user-tok", got)
	}
}

func TestResolveGatewayJWT_APIKeyCallerUsesExchangedToken(t *testing.T) {
	clearGatewayAccessCache()
	d := &Daemon{cfg: &config.Config{}}
	req := httptest.NewRequest(http.MethodPost, "/x", nil)
	// What jwtAuthMiddleware sends downstream for a "dk_..." caller: the
	// request's own Authorization header is still the raw key, but the
	// gateway-forwardable JWT lives in the context, stashed during exchange.
	req.Header.Set("Authorization", "Bearer dk_deadbeef_abc123")
	req = req.WithContext(withUserID(req.Context(), "bob"))
	req = req.WithContext(withGatewayToken(req.Context(), "real-jwt-from-exchange"))
	if got := d.resolveGatewayJWT(req); got != "real-jwt-from-exchange" {
		t.Fatalf("got %q, want the exchanged JWT, not the raw API key", got)
	}
}

func TestResolveGatewayJWT_ImpersonationUsesRefresh(t *testing.T) {
	clearGatewayAccessCache()

	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/auth/refresh" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "user-access-from-refresh",
			"refresh_token": "rt-rotated",
			"expires_in":    3600,
		})
	}))
	t.Cleanup(auth.Close)

	d := &Daemon{
		cfg: &config.Config{
			Auth: config.Auth{ServiceURL: auth.URL},
		},
	}
	d.ensureSecretStore().set("bob", bgAuthApp, bgAuthKey, "rt-bob")

	req := httptest.NewRequest(http.MethodPost, "/x", nil)
	req.Header.Set("Authorization", "Bearer service-tok")
	ctx := withUserID(req.Context(), "bob")
	ctx = withActor(ctx, "svc")
	req = req.WithContext(ctx)

	got := d.resolveGatewayJWT(req)
	if got != "user-access-from-refresh" {
		t.Fatalf("got %q, want user-access-from-refresh", got)
	}
	got2 := d.resolveGatewayJWT(req)
	if got2 != "user-access-from-refresh" {
		t.Fatalf("cache miss: %q", got2)
	}
	if v, ok := d.ensureSecretStore().get("bob", bgAuthApp, bgAuthKey); !ok || v != "rt-rotated" {
		t.Fatalf("rotated refresh not persisted: ok=%v v=%q", ok, v)
	}
}

func TestResolveGatewayJWT_ImpersonationSoftFallback(t *testing.T) {
	clearGatewayAccessCache()

	d := &Daemon{cfg: &config.Config{Auth: config.Auth{ServiceURL: "http://127.0.0.1:1"}}}
	req := httptest.NewRequest(http.MethodPost, "/x", nil)
	req.Header.Set("Authorization", "Bearer service-tok")
	ctx := withUserID(req.Context(), "bob")
	ctx = withActor(ctx, "svc")
	req = req.WithContext(ctx)

	if got := d.resolveGatewayJWT(req); got != "service-tok" {
		t.Fatalf("soft fallback got %q, want service-tok", got)
	}
}

func TestAuthBaseURL_FromJWKS(t *testing.T) {
	d := &Daemon{cfg: &config.Config{Auth: config.Auth{
		JWKSURL: "https://auth.fluxrt.dev/.well-known/jwks.json",
	}}}
	if got := d.authBaseURL(); got != "https://auth.fluxrt.dev" {
		t.Fatalf("got %q", got)
	}
}
