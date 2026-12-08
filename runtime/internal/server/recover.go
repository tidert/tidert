package server

import (
	"fmt"
	"net/http"
	"runtime/debug"

	"github.com/fluxrt/fluxrt/runtime/internal/platform/errsink"
)

func (d *Daemon) panicRecoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			rec := recover()
			if rec == nil {
				return
			}
			if rec == http.ErrAbortHandler {
				panic(rec)
			}
			stack := string(debug.Stack())
			if d.logger != nil {
				d.logger.Error("panic in HTTP handler",
					"method", r.Method, "path", r.URL.Path,
					"panic", fmt.Sprint(rec), "stack", stack)
			}
			// Capture is hot-path-safe (this only runs on an already-failed
			// request) and never blocks — a lock-free gate + a non-blocking send.
			d.errsink.Capture(errsink.Event{
				Kind:    "panic",
				Source:  r.Method + " " + r.URL.Path,
				Message: fmt.Sprint(rec),
				Stack:   stack,
				UserID:  userIDOf(r.Context()),
			})
			writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
		}()
		next.ServeHTTP(w, r)
	})
}
