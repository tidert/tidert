package routes

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/gateway/internal/auth"
)

func TestAdminAPIKeys_OnlyAnAdminListsOrRevokesSomeoneElsesKeys(t *testing.T) {
	h := &APIKeysHandler{}
	r := chi.NewRouter()
	r.Get("/admin/api-keys", h.AdminList)
	r.Delete("/admin/api-keys/{id}", h.AdminRevoke)
	for _, c := range []struct {
		method, path string
	}{{"GET", "/admin/api-keys"}, {"DELETE", "/admin/api-keys/k1"}} {
		req := httptest.NewRequest(c.method, c.path, nil)
		req.Header.Set("Authorization", "Bearer x")
		req = req.WithContext(auth.WithPrincipal(req.Context(), &auth.Principal{UserID: "alice", Roles: []string{"user"}}))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s %s by an ordinary user: %d, want 403", c.method, c.path, rec.Code)
		}
		req = httptest.NewRequest(c.method, c.path, nil)
		req.Header.Set("Authorization", "Bearer x")
		rec = httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without a principal: %d, want 401", c.method, c.path, rec.Code)
		}
	}
}
