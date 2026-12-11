package routes

import (
	"net/http"

	"github.com/tidert/tidert/gateway/internal/auth"
	"github.com/tidert/tidert/gateway/internal/metrics"
)

func AdminMetricsHandler(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.FromContext(r.Context())
	if !ok || p == nil || !p.IsAdmin() {
		writeJSON(w, http.StatusForbidden, errPayload("forbidden", "admin role required"))
		return
	}
	if auth.AdminSecondFactorMissing(p, r.URL.Path) {
		writeJSON(w, http.StatusForbidden, errPayload("mfa_required", "confirm your second factor"))
		return
	}
	metrics.Handler().ServeHTTP(w, r)
}
