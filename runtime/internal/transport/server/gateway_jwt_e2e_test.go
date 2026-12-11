package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/tidert/tidert/runtime/internal/platform/config"
)

// Simulates production middleware order after jwt+auth+actAs:
// userID=owner, actor=service. Then createSession wake must mint user JWT.
func TestE2E_GatewayJWT_ImpersonatedWakeUsesRefreshedUserToken(t *testing.T) {
	clearGatewayAccessCache()

	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/auth/refresh" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "e2e-user-access",
			"refresh_token": "e2e-rt-rotated",
			"expires_in":    3600,
		})
	}))
	t.Cleanup(auth.Close)

	h := newAPIHarness(t)
	h.daemon.cfg.Auth.ServiceURL = auth.URL
	runner := newFakeRunner()
	h.daemon.engine = runner
	h.daemon.ensureSecretStore().set("bob", bgAuthApp, bgAuthKey, "e2e-rt-bob")

	req := httptest.NewRequest(http.MethodPost, "/api/apps/app-1/sessions",
		strings.NewReader(`{"session_id":"e2e-lead-1","message":"score this lead"}`))
	req.Header.Set("Authorization", "Bearer service-jwt")
	req.Header.Set("Content-Type", "application/json")
	// Post jwtAuth+auth+actAs (routes.go): owner in userID, service in actor.
	ctx := withUserID(req.Context(), "bob")
	ctx = withActor(ctx, "svc")
	req = req.WithContext(ctx)

	rec := httptest.NewRecorder()
	h.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("createSession wake: %d %s", rec.Code, rec.Body.String())
	}
	var created map[string]any
	decodeBody(t, rec.Body.Bytes(), &created)
	if created["session_id"] != "e2e-lead-1" {
		t.Fatalf("session_id=%v", created["session_id"])
	}

	runner.waitCalled(t, 3*time.Second)
	in, n := runner.snapshot()
	if n < 1 {
		t.Fatal("engine not woken")
	}
	if in.UserJWT != "e2e-user-access" {
		t.Fatalf("UserJWT=%q want e2e-user-access (service bearer must not leak to gateway)", in.UserJWT)
	}
	if in.UserID != "bob" {
		t.Fatalf("UserID=%q want bob", in.UserID)
	}
	if v, ok := h.daemon.ensureSecretStore().get("bob", bgAuthApp, bgAuthKey); !ok || v != "e2e-rt-rotated" {
		t.Fatalf("rotated refresh not stored: ok=%v v=%q", ok, v)
	}
}

func TestE2E_GatewayJWT_ImpersonatedWakeSoftFallbackWithoutRefresh(t *testing.T) {
	clearGatewayAccessCache()
	h := newAPIHarness(t)
	h.daemon.cfg = &config.Config{Auth: config.Auth{Enabled: false, ServiceURL: "http://127.0.0.1:1"}}
	runner := newFakeRunner()
	h.daemon.engine = runner

	req := httptest.NewRequest(http.MethodPost, "/api/apps/app-1/sessions",
		strings.NewReader(`{"session_id":"e2e-soft-1","message":"hi"}`))
	req.Header.Set("Authorization", "Bearer service-jwt")
	req.Header.Set("Content-Type", "application/json")
	ctx := withUserID(req.Context(), "bob")
	ctx = withActor(ctx, "svc")
	req = req.WithContext(ctx)

	rec := httptest.NewRecorder()
	h.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	runner.waitCalled(t, 3*time.Second)
	in, _ := runner.snapshot()
	if in.UserJWT != "service-jwt" {
		t.Fatalf("soft fallback UserJWT=%q want service-jwt", in.UserJWT)
	}
}

func TestE2E_GatewayJWT_PostMessageImpersonatedUsesUserToken(t *testing.T) {
	clearGatewayAccessCache()
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "e2e-msg-access", "expires_in": 3600,
		})
	}))
	t.Cleanup(auth.Close)

	h := newAPIHarness(t)
	h.daemon.cfg.Auth.ServiceURL = auth.URL
	runner := newFakeRunner()
	h.daemon.engine = runner
	h.daemon.ensureSecretStore().set("bob", bgAuthApp, bgAuthKey, "e2e-rt")

	_, body := h.do(t, "POST", "/api/apps/app-1/sessions", "bob", `{}`)
	var created map[string]any
	decodeBody(t, body, &created)
	sid := created["session_id"].(string)

	req := httptest.NewRequest(http.MethodPost, "/api/apps/app-1/sessions/"+sid+"/messages",
		strings.NewReader(`{"content":"follow-up"}`))
	req.Header.Set("Authorization", "Bearer service-jwt")
	req.Header.Set("Content-Type", "application/json")
	ctx := withUserID(req.Context(), "bob")
	ctx = withActor(ctx, "svc")
	req = req.WithContext(ctx)

	rec := httptest.NewRecorder()
	h.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated && rec.Code != http.StatusAccepted {
		t.Fatalf("postMessage: %d %s", rec.Code, rec.Body.String())
	}
	runner.waitCalled(t, 3*time.Second)
	in, _ := runner.snapshot()
	if in.UserJWT != "e2e-msg-access" {
		t.Fatalf("postMessage UserJWT=%q want e2e-msg-access", in.UserJWT)
	}
}

func TestE2E_GatewayJWT_ActAsMiddlewareOrderMintsUserJWT(t *testing.T) {
	// Full middleware chain as in routes.go: authMiddleware → actAsMiddleware.
	clearGatewayAccessCache()
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "e2e-chain-access", "expires_in": 3600,
		})
	}))
	t.Cleanup(auth.Close)

	h := newAPIHarness(t)
	h.daemon.cfg.Auth.ServiceURL = auth.URL
	h.daemon.cfg.Auth.Enabled = false
	runner := newFakeRunner()
	h.daemon.engine = runner
	h.daemon.ensureSecretStore().set("bob", bgAuthApp, bgAuthKey, "e2e-rt")

	bare := http.HandlerFunc(h.daemon.createSession)
	chain := authMiddleware(h.daemon.actAsMiddleware(bare))

	req := httptest.NewRequest(http.MethodPost, "/api/apps/app-1/sessions",
		strings.NewReader(`{"session_id":"e2e-chain-1","message":"wake"}`))
	req.Header.Set("X-User-ID", "svc")
	req.Header.Set("X-Act-As-User", "bob")
	req.Header.Set("Authorization", "Bearer service-jwt")
	req.Header.Set("Content-Type", "application/json")
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("app_id", "app-1")
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))

	rec := httptest.NewRecorder()
	chain.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("chain create: %d %s", rec.Code, rec.Body.String())
	}
	runner.waitCalled(t, 3*time.Second)
	in, _ := runner.snapshot()
	if in.UserJWT != "e2e-chain-access" {
		t.Fatalf("chain UserJWT=%q want e2e-chain-access", in.UserJWT)
	}
}
