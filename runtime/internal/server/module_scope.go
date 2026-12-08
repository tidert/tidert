package server

import (
	"net/http"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/application/modulescope"
)

func (d *Daemon) moduleScope(next http.Handler) http.Handler {
	if d.scope == nil {
		return next
	}
	byOrigin := d.scope.Middleware(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c := ClaimsOf(r.Context()); c != nil {
			if m, _ := c.Raw["module"].(string); strings.TrimSpace(m) != "" {
				next.ServeHTTP(w, r.WithContext(modulescope.WithModule(r.Context(), strings.TrimSpace(m))))
				return
			}
		}
		byOrigin.ServeHTTP(w, r)
	})
}
