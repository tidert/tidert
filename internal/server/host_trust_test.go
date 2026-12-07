package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
)

// asRole sets the caller's verified roles from a test header, standing in for
// the claims a real JWT would carry.
func asRole(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if role := r.Header.Get("X-Test-Role"); role != "" {
			r = r.WithContext(withClaims(r.Context(), &VerifierClaims{UserID: r.Header.Get("X-User-ID"), Roles: []string{role}}))
		}
		next.ServeHTTP(w, r)
	})
}

// On a server shared by several users, a user who is not an administrator
// cannot make the daemon read a path of the machine, nor fetch and run an
// app's tools; an administrator can.
func TestHostTrust_OnASharedServerOnlyAnAdminActsOnTheMachine(t *testing.T) {
	h := newAppMgrHarness(t)
	h.daemon.jwtVerifier = &JWTVerifier{}
	r := chi.NewRouter()
	r.Group(func(r chi.Router) {
		r.Use(asRole)
		r.Use(authMiddleware)
		d := h.daemon
		d.mountAppRoutes(r)
		r.Post("/api/apps/{app_id}/requirements/provision", d.provisionRequirements)
	})
	h.mux = r

	code, _ := h.do(t, "POST", "/api/apps/install", "mallory", map[string]any{"source": h.srcDir})
	if code != http.StatusForbidden {
		t.Fatalf("a user installed from a path of the server: %d", code)
	}
	code, _ = h.do(t, "POST", "/api/apps/chat/requirements/provision", "mallory", nil)
	if code != http.StatusForbidden {
		t.Fatalf("a user made the daemon fetch an app's tools: %d", code)
	}

	req := httptest.NewRequest("POST", "/api/apps/install", jsonBody(t, map[string]any{"source": h.srcDir}))
	req.Header.Set("X-User-ID", "root")
	req.Header.Set("X-Test-Role", "admin")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("an administrator installs from the server: %d %s", rec.Code, rec.Body.String())
	}
}

// A daemon without authentication serves one user on their own machine: that
// user may install from their disk.
func TestHostTrust_TheOwnerOfALocalDaemonActsOnTheirMachine(t *testing.T) {
	d := &Daemon{}
	if !d.mayActOnHost(context.Background()) {
		t.Fatal("a local daemon without authentication belongs to its user")
	}
	d.jwtVerifier = &JWTVerifier{}
	if d.mayActOnHost(context.Background()) {
		t.Fatal("on a shared server a user without the admin role may not act on the machine")
	}
	if !d.mayActOnHost(withClaims(context.Background(), &VerifierClaims{Roles: []string{"admin"}})) {
		t.Fatal("an administrator may act on the machine")
	}
}

func jsonBody(t *testing.T, v any) *bytes.Reader {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(b)
}
