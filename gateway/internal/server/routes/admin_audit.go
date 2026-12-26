package routes

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/tidert/tidert/gateway/internal/audit"
)

func (h *AdminHandler) AuditLog(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(w, r) {
		return
	}
	win, ok := mustWindow(w, r, 30, h.MaxDays)
	if !ok {
		return
	}
	limit, ok := mustLimit(w, r, 100, 500)
	if !ok {
		return
	}
	q := r.URL.Query()
	var before int64
	if c := strings.TrimSpace(q.Get("cursor")); c != "" {
		v, err := strconv.ParseInt(c, 10, 64)
		if err != nil || v <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"detail": "cursor must be the next_cursor of a previous page"})
			return
		}
		before = v
	}
	page, err := audit.List(r.Context(), h.DB, audit.Filter{
		From:       win.From,
		Until:      win.Until(),
		Actor:      strings.TrimSpace(q.Get("actor")),
		TargetKind: strings.TrimSpace(q.Get("target_kind")),
		TargetID:   strings.TrimSpace(q.Get("target_id")),
		Query:      strings.TrimSpace(q.Get("q")),
		FailedOnly: q.Get("failed") == "1" || q.Get("failed") == "true",
		Before:     before,
		Limit:      limit,
	})
	if err != nil {
		writeDBError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (h *AdminHandler) AuditSummary(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(w, r) {
		return
	}
	win, ok := mustWindow(w, r, 30, h.MaxDays)
	if !ok {
		return
	}
	f, err := audit.Summarize(r.Context(), h.DB, win.From, win.Until())
	if err != nil {
		writeDBError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, f)
}
