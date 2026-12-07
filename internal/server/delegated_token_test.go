package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestDelegatedToken_ReachesOnlyTheAPIAndTheAgentsItWasGranted(t *testing.T) {
	key := newRSAKey(t, "key-1")
	ts := newJWKSTestServer(t, key)
	v := makeVerifier(t, ts, ts.URL(), "")
	now := time.Now().Unix()
	delegated := key.sign(t, jwt.MapClaims{"sub": "ada", "iss": ts.URL(), "iat": now, "exp": now + 300, "type": "access", "jti": "d1",
		"agents": []any{"support"}, "act": map[string]any{"sub": "https://mcp.fluxrt.dev"}})
	normal := key.sign(t, jwt.MapClaims{"sub": "ada", "iss": ts.URL(), "iat": now, "exp": now + 300, "type": "access", "jti": "n1"})
	h := jwtAuthMiddleware(v, false, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))

	call := func(token, path string, inner bool) int {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		if inner {
			req = req.WithContext(context.WithValue(req.Context(), v1PrincipalKey, &v1Principal{Kind: v1Account, Account: "ada"}))
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	cases := []struct {
		token, path string
		inner       bool
		want        int
		why         string
	}{
		{delegated, "/v1/agents", false, http.StatusNoContent, "the API itself"},
		{delegated, "/api/apps/support/sessions", true, http.StatusNoContent, "an agent it was granted, from inside the API"},
		{delegated, "/api/apps/ava/sessions", true, http.StatusForbidden, "an agent it was not granted, even from inside the API"},
		{delegated, "/api/apps/support/sessions", false, http.StatusForbidden, "the daemon's own routes from outside"},
		{delegated, "/api/admin/apps", false, http.StatusForbidden, "the administration"},
		{normal, "/api/apps/ava/sessions", false, http.StatusNoContent, "a normal session token is not restricted"},
	}
	for _, c := range cases {
		if got := call(c.token, c.path, c.inner); got != c.want {
			t.Fatalf("%s: %s gave %d, want %d", c.why, c.path, got, c.want)
		}
	}
}
