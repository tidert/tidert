package server

import (
	"net/http"

	"github.com/go-chi/chi/v5"
)

func (d *Daemon) listTemplates(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "app_id")
	out := []map[string]any{}
	if d.appMgr != nil {
		if rt, err := d.appMgr.Get(r.Context(), appID); err == nil && rt != nil && rt.Definition != nil {
			for _, t := range rt.Definition.Templates {
				if t.ID == "" {
					continue
				}
				item := map[string]any{
					"id":          t.ID,
					"name":        t.Name,
					"description": t.Description,
				}
				out = append(out, item)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"templates": out})
}


