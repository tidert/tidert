package middleware

import (
	"crypto/subtle"
	"net/http"
	"strings"
)

// RequireBearer lets through only requests carrying this exact bearer token.
// An empty token lets everyone through.
func RequireBearer(token string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if token != "" {
				got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
				if !ok || subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
					rejectAuth(w, "missing_or_invalid_token")
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
