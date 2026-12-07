package server

import (
	"net/http"
	"sort"

	"github.com/go-chi/chi/v5"
)

// agentSessionsForPicker lists an agent's addressable sessions for the @-mention
// picker: each labelled by the task it carries (task_ref) or its own title.
func (d *Daemon) agentSessionsForPicker(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "app_id")
	userID := userIDOf(r.Context())
	summaries, err := d.walkSessionMeta(appID, userID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list_failed", err.Error())
		return
	}
	type item struct {
		SessionID string `json:"session_id"`
		Title     string `json:"title,omitempty"`
		TaskRef   string `json:"task_ref,omitempty"`
		Running   bool   `json:"running"`
		UpdatedAt string `json:"updated_at,omitempty"`
	}
	out := []item{}
	for _, s := range summaries {
		if s.Closed {
			continue
		}
		ref := ""
		if f := sessionLabels.Ref; f != nil && d.gdb != nil {
			ref = f(d, r.Context(), userID, s.SessionID)
		}
		out = append(out, item{
			SessionID: s.SessionID,
			Title:     s.Title,
			TaskRef:   ref,
			Running:   s.TurnActive || (d.sessionRunner != nil && d.sessionRunner.IsRunning(s.SessionID)),
			UpdatedAt: s.UpdatedAt,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Running != out[j].Running {
			return out[i].Running
		}
		return out[i].UpdatedAt > out[j].UpdatedAt
	})
	if len(out) > 20 {
		out = out[:20]
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": out})
}
