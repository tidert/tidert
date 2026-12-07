package server

import (
	"net/http"
	"strings"
)

// sessionPath reads /api/apps/{app}/sessions/{session}[/…]: the app and the
// conversation a request names. Listing, creating and searching are not one.
func sessionPath(path string) (app, sid string, ok bool) {
	rest, found := strings.CutPrefix(path, "/api/apps/")
	if !found {
		return "", "", false
	}
	parts := strings.SplitN(rest, "/", 4)
	if len(parts) < 3 || parts[0] == "" || parts[1] != "sessions" || parts[2] == "" || parts[2] == "search" {
		return "", "", false
	}
	return parts[0], parts[2], true
}

// sessionAppGuard: a conversation is only reached under its own app. The routes
// check that the caller owns the conversation, and many then act as the app in
// the address (its agent, tools, database, secrets): another app's id there
// would run the caller's conversation as that app. Same answer as an unknown
// conversation.
func (d *Daemon) sessionAppGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if app, sid, ok := sessionPath(r.URL.Path); ok && d.sessionStore != nil {
			if state, err := d.sessionStore.State(sid); err == nil && state != nil {
				state.RLock()
				owner := state.AppID
				state.RUnlock()
				if owner != "" && owner != app {
					writeError(w, http.StatusNotFound, "session_not_found", "session not found")
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}
