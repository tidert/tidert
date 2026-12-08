package server

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

func (d *Daemon) listBackgroundTasks(w http.ResponseWriter, r *http.Request) {
	sid := sessionIDParam(r)
	state, err := d.requireOwnedSession(r.Context(), sid)
	if err != nil {
		writeError(w, errStatus(err), errCode(err), err.Error())
		return
	}
	state.RLock()
	durable := append([]sessionstore.BackgroundTaskState(nil), state.BackgroundTasks...)
	state.RUnlock()
	resp := map[string]any{"session_id": sid, "tasks": durable, "count": len(durable)}
	if d.background != nil {
		if live, lerr := d.background.List(r.Context(), sid); lerr == nil {
			resp["live"] = live
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (d *Daemon) cancelBackgroundTask(w http.ResponseWriter, r *http.Request) {
	sid := sessionIDParam(r)
	taskID := chi.URLParam(r, "task_id")
	if _, err := d.requireOwnedSession(r.Context(), sid); err != nil {
		writeError(w, errStatus(err), errCode(err), err.Error())
		return
	}
	if d.background == nil {
		writeError(w, http.StatusServiceUnavailable, "background_unavailable", "background manager not running")
		return
	}
	if err := d.background.Cancel(r.Context(), sid, taskID); err != nil {
		writeError(w, http.StatusNotFound, "task_not_found", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"session_id": sid, "task_id": taskID, "cancelled": true})
}
