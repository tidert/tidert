package server

import (
	"log/slog"
	"net/http"
	"os"
	"strings"

	"gorm.io/gorm"
)

// readableAnywhere opens a public, credential-free endpoint to any origin, so a page served
// from another site can read what is already shown to anyone: no credentials ever cross.
func readableAnywhere(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		next.ServeHTTP(w, r)
	})
}

func withoutApp(q *gorm.DB, r *http.Request) *gorm.DB {
	if app := strings.TrimSpace(r.URL.Query().Get("exclude_app")); app != "" {
		return q.Where("app_id <> ?", app)
	}
	return q
}

func adminOnly(w http.ResponseWriter, r *http.Request) bool {
	if !callerIsAdmin(r.Context()) {
		writeError(w, http.StatusForbidden, "admin_only", "only an administrator can use this")
		return false
	}
	if c := ClaimsOf(r.Context()); c == nil || c.Raw["mfa"] != true {
		if strings.EqualFold(strings.TrimSpace(os.Getenv("FLUXRT_ADMIN_REQUIRE_MFA")), "true") {
			writeError(w, http.StatusForbidden, "mfa_required", "confirm your second factor to use the administration")
			return false
		}
		slog.Warn("admin without second factor", "user", userIDOf(r.Context()), "path", r.URL.Path)
	}
	return true
}
