package server

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
)

func (d *Daemon) getAppLastUsed(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "app_id")
	if !d.appVisibleGate(w, r, appID) {
		return
	}
	userID := userIDOf(r.Context())
	summaries, err := d.walkSessionMeta(appID, userID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list_failed", err.Error())
		return
	}
	last := lastUsedOf(summaries)
	if last.IsZero() {
		writeJSON(w, http.StatusOK, map[string]any{"last_used_at": nil})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"last_used_at": last.UTC().Format(time.RFC3339)})
}

func lastUsedOf(summaries []sessionSummary) time.Time {
	var last time.Time
	for _, s := range summaries {
		for _, raw := range []string{s.UpdatedAt, s.StartedAt} {
			if at, err := time.Parse(time.RFC3339Nano, raw); err == nil && at.After(last) {
				last = at
			}
		}
	}
	return last
}
