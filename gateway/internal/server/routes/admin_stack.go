package routes

import (
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/tidert/tidert/gateway/internal/auth"
)

type AdminStackHandler struct {
	*AdminHandler
}

const (
	maxStackObjects   = 10000
	maxStackRevision  = 200
	maxStackObjectLen = 300
)

var stackFingerprint = regexp.MustCompile(`^[0-9a-f]{8,128}$`)

type stackTrace struct {
	Source string `json:"source"`
	Live   string `json:"live"`
}

type stackAppliedWrite struct {
	Revision string                `json:"revision"`
	Objects  map[string]stackTrace `json:"objects"`
	Forget   []string              `json:"forget"`
}

func validStackObject(name string) bool {
	if name == "" || len(name) > maxStackObjectLen || !strings.Contains(name, "/") {
		return false
	}
	for _, c := range name {
		if c < 0x20 || c == 0x7f {
			return false
		}
	}
	return true
}

func (h *AdminStackHandler) GetApplied(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(w, r) {
		return
	}
	rows, err := h.DB.Query(r.Context(), `
		SELECT object, source_fingerprint, live_fingerprint, revision, applied_by, applied_at_ns
		FROM gateway_stack_applied ORDER BY object`)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errPayload("db_error", err.Error()))
		return
	}
	defer rows.Close()
	objects := map[string]any{}
	for rows.Next() {
		var object, source, live, revision, by string
		var at int64
		if err := rows.Scan(&object, &source, &live, &revision, &by, &at); err != nil {
			writeJSON(w, http.StatusInternalServerError, errPayload("db_error", err.Error()))
			return
		}
		objects[object] = map[string]any{
			"source":     source,
			"live":       live,
			"revision":   revision,
			"applied_by": by,
			"applied_at": time.Unix(0, at).UTC().Format(time.RFC3339),
		}
	}
	if err := rows.Err(); err != nil {
		writeJSON(w, http.StatusInternalServerError, errPayload("db_error", err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"objects": objects})
}

func (h *AdminStackHandler) PutApplied(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(w, r) {
		return
	}
	var body stackAppliedWrite
	if err := decodeJSON(r, &body); err != nil {
		badJSON(w, err)
		return
	}
	if len(body.Revision) > maxStackRevision {
		writeJSON(w, http.StatusBadRequest, errPayload("invalid_revision", "revision is longer than 200 characters"))
		return
	}
	if len(body.Objects)+len(body.Forget) > maxStackObjects {
		writeJSON(w, http.StatusBadRequest, errPayload("too_many_objects", "at most 10000 objects per call"))
		return
	}
	for name, t := range body.Objects {
		if !validStackObject(name) {
			writeJSON(w, http.StatusBadRequest, errPayload("invalid_object", "object names are <kind>/<name>, up to 300 characters: "+name))
			return
		}
		if !stackFingerprint.MatchString(t.Source) || !stackFingerprint.MatchString(t.Live) {
			writeJSON(w, http.StatusBadRequest, errPayload("invalid_fingerprint", "fingerprints are 8 to 128 lowercase hex characters: "+name))
			return
		}
	}
	for _, name := range body.Forget {
		if !validStackObject(name) {
			writeJSON(w, http.StatusBadRequest, errPayload("invalid_object", "object names are <kind>/<name>, up to 300 characters: "+name))
			return
		}
	}
	by := ""
	if p, ok := auth.FromContext(r.Context()); ok && p != nil {
		by = p.UserID
	}
	now := time.Now().UnixNano()
	for name, t := range body.Objects {
		if _, err := h.DB.Exec(r.Context(), `
			INSERT INTO gateway_stack_applied (object, source_fingerprint, live_fingerprint, revision, applied_by, applied_at_ns)
			VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (object) DO UPDATE SET
			    source_fingerprint = EXCLUDED.source_fingerprint,
			    live_fingerprint = EXCLUDED.live_fingerprint,
			    revision = EXCLUDED.revision,
			    applied_by = EXCLUDED.applied_by,
			    applied_at_ns = EXCLUDED.applied_at_ns`,
			name, t.Source, t.Live, body.Revision, by, now); err != nil {
			writeJSON(w, http.StatusInternalServerError, errPayload("db_error", err.Error()))
			return
		}
	}
	for _, name := range body.Forget {
		if _, err := h.DB.Exec(r.Context(), `DELETE FROM gateway_stack_applied WHERE object = $1`, name); err != nil {
			writeJSON(w, http.StatusInternalServerError, errPayload("db_error", err.Error()))
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"recorded": len(body.Objects), "forgotten": len(body.Forget)})
}
