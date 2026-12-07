package middleware

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/gateway/internal/auth"
)

// helper: build a request with a principal pre-stashed in the ctx.
func reqWithPrincipal(p *auth.Principal) *http.Request {
	r := httptest.NewRequest("GET", "/x", nil)
	ctx := auth.WithPrincipal(r.Context(), p)
	return r.WithContext(ctx)
}

// nextOK is a trivial handler that records being called.
type nextOK struct{ called bool }

func (n *nextOK) ServeHTTP(http.ResponseWriter, *http.Request) { n.called = true }

// TestRequireScope_JWTBypassesEnforcement: a JWT principal (TokenType
// "access") sails through RequireScope regardless of scope list.
func TestRequireScope_JWTBypassesEnforcement(t *testing.T) {
	mw := RequireScope("chat:write")
	next := &nextOK{}
	w := httptest.NewRecorder()
	p := &auth.Principal{TokenType: "access", Roles: []string{"developer"}}
	mw(next).ServeHTTP(w, reqWithPrincipal(p))
	if !next.called {
		t.Error("JWT was blocked — must bypass")
	}
	if w.Code != 200 {
		t.Errorf("status=%d, want 200 (JWT)", w.Code)
	}
}

// TestRequireScope_APIKeyWithMatchingScope: API-key principal carrying
// the required scope passes.
func TestRequireScope_APIKeyWithMatchingScope(t *testing.T) {
	mw := RequireScope("chat:write")
	next := &nextOK{}
	w := httptest.NewRecorder()
	p := &auth.Principal{TokenType: "api_key", Roles: []string{"chat:write", "models:read"}}
	mw(next).ServeHTTP(w, reqWithPrincipal(p))
	if !next.called {
		t.Errorf("API key with scope blocked: %d", w.Code)
	}
}

// TestRequireScope_APIKeyWithoutMatchingScope: API-key principal missing
// the scope is rejected with 403.
func TestRequireScope_APIKeyWithoutMatchingScope(t *testing.T) {
	mw := RequireScope("chat:write")
	next := &nextOK{}
	w := httptest.NewRecorder()
	p := &auth.Principal{TokenType: "api_key", Roles: []string{"models:read"}}
	mw(next).ServeHTTP(w, reqWithPrincipal(p))
	if next.called {
		t.Error("next was called despite missing scope")
	}
	if w.Code != http.StatusForbidden {
		t.Errorf("status=%d, want 403", w.Code)
	}
	var body map[string]any
	_ = json.NewDecoder(w.Body).Decode(&body)
	detail, _ := body["detail"].(map[string]any)
	if detail["code"] != "forbidden_scope" {
		t.Errorf("error code = %v, want forbidden_scope", detail["code"])
	}
	reason, _ := detail["reason"].(string)
	if !strings.Contains(reason, "chat:write") {
		t.Errorf("reason did not mention scope: %q", reason)
	}
}

// TestRequireScope_NoPrincipalWithAuthHeader: defensive - request carries
// an Authorization header but no principal landed in context, meaning the
// caller stacked the middleware wrong; reject with 403 + diagnostic.
func TestRequireScope_NoPrincipalWithAuthHeader(t *testing.T) {
	mw := RequireScope("chat:write")
	next := &nextOK{}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/x", nil)
	r.Header.Set("Authorization", "Bearer dummy")
	mw(next).ServeHTTP(w, r)
	if next.called {
		t.Error("next was called despite missing principal")
	}
	if w.Code != http.StatusForbidden {
		t.Errorf("status=%d, want 403", w.Code)
	}
}

// TestRequireScope_AuthOffBypass: no Authorization header + no principal
// = auth-off escape hatch (FLUXRT_GATEWAY_AUTH_DISABLED=1, tests, local
// dev). RequireScope must pass-through; otherwise the escape hatch is
// unusable.
func TestRequireScope_AuthOffBypass(t *testing.T) {
	mw := RequireScope("chat:write")
	next := &nextOK{}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/x", nil)
	mw(next).ServeHTTP(w, r)
	if !next.called {
		t.Error("auth-off mode should bypass scope check")
	}
	if w.Code != 200 {
		t.Errorf("status=%d, want 200", w.Code)
	}
}

// TestRequireAnyScope_AllScopesPresent: OR semantics — any one match passes.
func TestRequireAnyScope_AllScopesPresent(t *testing.T) {
	mw := RequireAnyScope("a", "b", "c")
	next := &nextOK{}
	w := httptest.NewRecorder()
	p := &auth.Principal{TokenType: "api_key", Roles: []string{"b"}}
	mw(next).ServeHTTP(w, reqWithPrincipal(p))
	if !next.called {
		t.Errorf("OR: holder of b should pass when any of {a,b,c} required (got %d)", w.Code)
	}
}

// TestRequireAnyScope_NoneMatches: API key with none of the required
// scopes is rejected.
func TestRequireAnyScope_NoneMatches(t *testing.T) {
	mw := RequireAnyScope("a", "b")
	next := &nextOK{}
	w := httptest.NewRecorder()
	p := &auth.Principal{TokenType: "api_key", Roles: []string{"c"}}
	mw(next).ServeHTTP(w, reqWithPrincipal(p))
	if next.called {
		t.Error("next called without any matching scope")
	}
	if w.Code != http.StatusForbidden {
		t.Errorf("status=%d, want 403", w.Code)
	}
}

// TestRequireAnyScope_EmptyListIsPassThrough: defensive degenerate case
// — never silently break routes mid-deploy.
func TestRequireAnyScope_EmptyListIsPassThrough(t *testing.T) {
	mw := RequireAnyScope()
	next := &nextOK{}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/x", nil)
	// no principal, no scope list — should still pass through. The
	// route's own auth check guards the actual access.
	mw(next).ServeHTTP(w, r)
	if !next.called {
		t.Errorf("empty list should pass through (got %d)", w.Code)
	}
}

// TestRequireScope_ConcurrentCallsAreIndependent: race detector check.
// 100 goroutines hammer the same middleware with different principals;
// each gets the correct verdict, no shared mutable state.
func TestRequireScope_ConcurrentCallsAreIndependent(t *testing.T) {
	mw := RequireScope("x")
	const N = 100
	type result struct{ allowed bool }
	results := make(chan result, N)
	for i := 0; i < N; i++ {
		go func(i int) {
			next := &nextOK{}
			w := httptest.NewRecorder()
			roles := []string{"y"}
			if i%2 == 0 {
				roles = []string{"x"}
			}
			p := &auth.Principal{TokenType: "api_key", Roles: roles}
			mw(next).ServeHTTP(w, reqWithPrincipal(p))
			results <- result{allowed: next.called}
		}(i)
	}
	allowed := 0
	for i := 0; i < N; i++ {
		if (<-results).allowed {
			allowed++
		}
	}
	// half had matching scope, half didn't
	if allowed != N/2 {
		t.Errorf("expected %d allowed, got %d", N/2, allowed)
	}
}

// TestRequireScope_ContextProperlyForwarded: the principal must reach
// the next handler — middleware mustn't strip the ctx.
func TestRequireScope_ContextProperlyForwarded(t *testing.T) {
	mw := RequireScope("chat:write")
	var ctxSeen context.Context
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctxSeen = r.Context()
	})
	w := httptest.NewRecorder()
	p := &auth.Principal{TokenType: "api_key", Roles: []string{"chat:write"}}
	mw(next).ServeHTTP(w, reqWithPrincipal(p))
	if ctxSeen == nil {
		t.Fatal("next not called")
	}
	got, ok := auth.FromContext(ctxSeen)
	if !ok || got != p {
		t.Errorf("principal not propagated through middleware")
	}
}
