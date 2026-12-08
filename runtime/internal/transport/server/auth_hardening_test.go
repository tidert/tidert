package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// A forged or expired token never reaches a handler, even in dev mode: dev mode
// only lets a request without any token through, on this machine.
func TestJWTMiddleware_AnInvalidTokenIsRefusedEvenInDevMode(t *testing.T) {
	key := newRSAKey(t, "key-1")
	ts := newJWKSTestServer(t, key)
	v := makeVerifier(t, ts, ts.URL(), "")

	reached := ""
	h := http.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = userIDOf(r.Context())
		w.WriteHeader(http.StatusOK)
	}))
	h = jwtAuthMiddleware(v, true, nil)(authMiddleware(h))

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/apps", nil)
	req.Header.Set("Authorization", "Bearer forged.token.value")
	req.Header.Set("X-User-ID", "victim")
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401: a forged token must be refused", rec.Code)
	}
	if reached != "" {
		t.Fatalf("the handler ran as %q with a forged token", reached)
	}
}
