package server

import (
	"net/http"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/config"
)

func aliceIsAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-User-ID") == "alice" {
			r = r.WithContext(withClaims(r.Context(), &VerifierClaims{Roles: []string{"admin"}}))
		}
		next.ServeHTTP(w, r)
	})
}

func sarahHarness(t *testing.T) *appMgrHarness {
	t.Helper()
	h, _ := teamChannelHarness(t)
	d := h.daemon
	if err := d.gdb.AutoMigrate(&models.AgentIdentity{}); err != nil {
		t.Fatal(err)
	}
	if err := d.gdb.Create(&models.AgentIdentity{ID: "id-sarah", OwnerScope: "user:alice", Handle: "sarah", Name: "Sarah", AppID: "chat", CreatedBy: "alice"}).Error; err != nil {
		t.Fatal(err)
	}
	if d.cfg == nil {
		d.cfg = &config.Config{}
	}
	return h
}
