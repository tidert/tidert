package routes

import (
	"net/http"

	"github.com/tidert/tidert/gateway/internal/providercatalog"
)

func (h *AdminHandler) ProviderCatalog(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(w, r) {
		return
	}
	added := map[string]bool{}
	rows, err := h.DB.Query(r.Context(), `SELECT slug FROM gateway_providers WHERE archived_at IS NULL`)
	if err != nil {
		writeDBError(w, r, err)
		return
	}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			rows.Close()
			writeDBError(w, r, err)
			return
		}
		added[s] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		writeDBError(w, r, err)
		return
	}
	type entry struct {
		providercatalog.Provider
		Added  bool     `json:"added"`
		Params []string `json:"params"`
	}
	offered := providercatalog.Offered()
	out := make([]entry, 0, len(offered))
	for _, p := range offered {
		out = append(out, entry{p, added[p.Slug], append([]string{}, p.Params()...)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"providers": out})
}
