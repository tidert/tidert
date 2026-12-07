package routes

import (
	"net/http"
	"net/url"

	"github.com/go-chi/chi/v5"
)

// pathParam returns a path parameter as it is stored: chi routes on the escaped path when the request has one, so an id that holds a
// ':' or a '#' (a runtime user "rellay:…", a session or run id) arrives still %-encoded and would match nothing. Every handler reads
// its path parameters through here.
func pathParam(r *http.Request, key string) string {
	v := chi.URLParam(r, key)
	if dec, err := url.PathUnescape(v); err == nil {
		return dec
	}
	return v
}
