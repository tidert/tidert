package routes

import (
	"errors"
	"github.com/jackc/pgx/v5"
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
	Source   string `json:"source"`
	Live     string `json:"live"`
	Pending  bool   `json:"pending"`
	Expected string `json:"expected,omitempty"`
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
		SELECT object, source_fingerprint, live_fingerprint, revision, applied_by, applied_at_ns, pending, expected_fingerprint
		FROM gateway_stack_applied ORDER BY object`)
	if err != nil {
		writeDBError(w, r, err)
		return
	}
	defer rows.Close()
	objects := map[string]any{}
	for rows.Next() {
		var object, source, live, revision, by, expected string
		var at int64
		var pending bool
		if err := rows.Scan(&object, &source, &live, &revision, &by, &at, &pending, &expected); err != nil {
			writeDBError(w, r, err)
			return
		}
		objects[object] = map[string]any{
			"source":     source,
			"live":       live,
			"revision":   revision,
			"applied_by": by,
			"applied_at": time.Unix(0, at).UTC().Format(time.RFC3339),
			"pending":    pending,
			"expected":   expected,
		}
	}
	if err := rows.Err(); err != nil {
		writeDBError(w, r, err)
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
		if !stackFingerprint.MatchString(t.Source) || !stackFingerprint.MatchString(t.Live) || (t.Expected != "" && !stackFingerprint.MatchString(t.Expected)) {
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
	tx, err := h.DB.Begin(r.Context())
	if err != nil {
		writeDBError(w, r, err)
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()
	for name, t := range body.Objects {
		if _, err := tx.Exec(r.Context(), `
			INSERT INTO gateway_stack_applied (object, source_fingerprint, live_fingerprint, revision, applied_by, applied_at_ns, pending, expected_fingerprint)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			ON CONFLICT (object) DO UPDATE SET
			    source_fingerprint = EXCLUDED.source_fingerprint,
			    live_fingerprint = EXCLUDED.live_fingerprint,
			    revision = EXCLUDED.revision,
			    applied_by = EXCLUDED.applied_by,
			    applied_at_ns = EXCLUDED.applied_at_ns,
			    pending = EXCLUDED.pending,
			    expected_fingerprint = EXCLUDED.expected_fingerprint`,
			name, t.Source, t.Live, body.Revision, by, now, t.Pending, t.Expected); err != nil {
			writeDBError(w, r, err)
			return
		}
	}
	for _, name := range body.Forget {
		if _, err := tx.Exec(r.Context(), `DELETE FROM gateway_stack_applied WHERE object = $1`, name); err != nil {
			writeDBError(w, r, err)
			return
		}
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeDBError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"recorded": len(body.Objects), "forgotten": len(body.Forget)})
}

const (
	stackLockMinTTL   = 30
	stackLockMaxTTL   = 3600
	stackLockMaxLabel = 200
)

var stackLockHolder = regexp.MustCompile(`^[0-9a-f]{16,64}$`)

type stackLockWrite struct {
	Holder     string `json:"holder"`
	Label      string `json:"label"`
	TTLSeconds int    `json:"ttl_seconds"`
	Renew      bool   `json:"renew"`
}

func (h *AdminStackHandler) lockState(r *http.Request) (map[string]any, error) {
	var label string
	var acquired, expires int64
	err := h.DB.QueryRow(r.Context(), `SELECT label, acquired_at_ns, expires_at_ns FROM gateway_stack_lock WHERE name = 'apply'`).Scan(&label, &acquired, &expires)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"label":      label,
		"since":      time.Unix(0, acquired).UTC().Format(time.RFC3339),
		"expires_at": time.Unix(0, expires).UTC().Format(time.RFC3339),
	}, nil
}

func (h *AdminStackHandler) TakeLock(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(w, r) {
		return
	}
	var body stackLockWrite
	if err := decodeJSON(r, &body); err != nil {
		badJSON(w, err)
		return
	}
	if !stackLockHolder.MatchString(body.Holder) {
		writeJSON(w, http.StatusBadRequest, errPayload("invalid_holder", "holder is 16 to 64 lowercase hex characters"))
		return
	}
	if body.TTLSeconds < stackLockMinTTL || body.TTLSeconds > stackLockMaxTTL {
		writeJSON(w, http.StatusBadRequest, errPayload("invalid_ttl", "ttl_seconds is between 30 and 3600"))
		return
	}
	if len(body.Label) > stackLockMaxLabel || !validStackText(body.Label) {
		writeJSON(w, http.StatusBadRequest, errPayload("invalid_label", "label is up to 200 characters, with no control character"))
		return
	}
	now := time.Now()
	expires := now.Add(time.Duration(body.TTLSeconds) * time.Second).UnixNano()
	if body.Renew {
		tag, err := h.DB.Exec(r.Context(), `UPDATE gateway_stack_lock SET expires_at_ns = $2 WHERE name = 'apply' AND holder = $1`, body.Holder, expires)
		if err != nil {
			writeDBError(w, r, err)
			return
		}
		if tag.RowsAffected() == 0 {
			writeJSON(w, http.StatusConflict, errPayload("stack_lock_lost", "this apply no longer holds the gateway: its hold ended and another apply may have run since"))
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"expires_at": time.Unix(0, expires).UTC().Format(time.RFC3339)})
		return
	}
	for attempt := 0; ; attempt++ {
		tag, err := h.DB.Exec(r.Context(), `
		INSERT INTO gateway_stack_lock (name, holder, label, acquired_at_ns, expires_at_ns)
		VALUES ('apply', $1, $2, $3, $4)
		ON CONFLICT (name) DO UPDATE SET
		    holder = EXCLUDED.holder,
		    label = EXCLUDED.label,
		    acquired_at_ns = CASE WHEN gateway_stack_lock.holder = EXCLUDED.holder THEN gateway_stack_lock.acquired_at_ns ELSE EXCLUDED.acquired_at_ns END,
		    expires_at_ns = EXCLUDED.expires_at_ns
		WHERE gateway_stack_lock.holder = EXCLUDED.holder OR gateway_stack_lock.expires_at_ns < $3`,
			body.Holder, body.Label, now.UnixNano(), expires)
		if err != nil {
			writeDBError(w, r, err)
			return
		}
		if tag.RowsAffected() > 0 {
			break
		}
		state, err := h.lockState(r)
		if errors.Is(err, pgx.ErrNoRows) && attempt < 5 {
			continue
		}
		if err != nil {
			writeDBError(w, r, err)
			return
		}
		state["error"] = map[string]any{"code": "stack_locked", "message": "another apply holds this gateway", "type": "stack_locked"}
		state["detail"] = "stack_locked: another apply holds this gateway"
		writeJSON(w, http.StatusConflict, state)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"expires_at": time.Unix(0, expires).UTC().Format(time.RFC3339)})
}

func (h *AdminStackHandler) ReleaseLock(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(w, r) {
		return
	}
	holder := r.URL.Query().Get("holder")
	if !stackLockHolder.MatchString(holder) {
		writeJSON(w, http.StatusBadRequest, errPayload("invalid_holder", "holder is 16 to 64 lowercase hex characters"))
		return
	}
	if _, err := h.DB.Exec(r.Context(), `DELETE FROM gateway_stack_lock WHERE name = 'apply' AND holder = $1`, holder); err != nil {
		writeDBError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func validStackText(s string) bool {
	for _, c := range s {
		if c < 0x20 || c == 0x7f {
			return false
		}
	}
	return true
}

const (
	StackLockHeader        = "Stack-Lock"
	StackLockCheckedHeader = "Stack-Lock-Checked"
)

func (h *AdminStackHandler) Fence(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		holder := r.Header.Get(StackLockHeader)
		if holder == "" || r.Method == http.MethodGet || r.Method == http.MethodHead || r.URL.Path == "/admin/stack/lock" {
			next.ServeHTTP(w, r)
			return
		}
		var current string
		err := h.DB.QueryRow(r.Context(), `SELECT holder FROM gateway_stack_lock WHERE name = 'apply'`).Scan(&current)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			writeDBError(w, r, err)
			return
		}
		if current != holder {
			writeJSON(w, http.StatusConflict, errPayload("stack_lock_lost", "this apply no longer holds the gateway: its hold ended and another apply may have run since"))
			return
		}
		w.Header().Set(StackLockCheckedHeader, "1")
		next.ServeHTTP(w, r)
	})
}
