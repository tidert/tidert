package http

import (
	nethttp "net/http"
	"strings"
)

// projectCORSDispatch sends an origin the static allowlist refuses, but an
// enabled published project admits, to the project CORS handler. Every other
// request, including every origin the static list admits today, goes through
// the static handler unchanged.
func projectCORSDispatch(static []string, project func(string) bool, staticCORS, projectCORS func(nethttp.Handler) nethttp.Handler) func(nethttp.Handler) nethttp.Handler {
	return func(next nethttp.Handler) nethttp.Handler {
		viaStatic, viaProject := staticCORS(next), projectCORS(next)
		return nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
			origin := r.Header.Get("Origin")
			if origin != "" && !staticOriginAllowed(static, origin) && project(origin) {
				viaProject.ServeHTTP(w, r)
				return
			}
			viaStatic.ServeHTTP(w, r)
		})
	}
}

// staticOriginAllowed mirrors go-chi/cors v1.2.1 matching of AllowedOrigins: an
// empty list or "*" admits everything; otherwise a case-insensitive exact match
// or a single "*" wildcard matched as prefix + suffix.
func staticOriginAllowed(allowed []string, origin string) bool {
	if len(allowed) == 0 {
		return true
	}
	o := strings.ToLower(origin)
	for _, a := range allowed {
		a = strings.ToLower(a)
		if a == "*" || a == o {
			return true
		}
		if i := strings.IndexByte(a, '*'); i >= 0 {
			prefix, suffix := a[:i], a[i+1:]
			if len(o) >= len(prefix)+len(suffix) && strings.HasPrefix(o, prefix) && strings.HasSuffix(o, suffix) {
				return true
			}
		}
	}
	return false
}
