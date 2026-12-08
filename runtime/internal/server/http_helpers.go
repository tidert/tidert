package server

import (
	"net/http"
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
