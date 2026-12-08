package server

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/application/kb"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

type kbView struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	OwnerScope string `json:"owner_scope"`
	EmbedModel string `json:"embed_model,omitempty"`
	Dim        int    `json:"dim,omitempty"`
	CreatedAt  string `json:"created_at"`
}

func kbViewOf(m *models.KnowledgeBase) kbView {
	return kbView{
		ID: m.ID, Name: m.Name, OwnerScope: m.OwnerScope,
		EmbedModel: m.EmbedModel, Dim: m.Dim,
		CreatedAt: m.CreatedAt.UTC().Format("2006-01-02T15:04:05Z07:00"),
	}
}

// kbCaller resolves the signed-in user and a ready store, or writes the error.
func (d *Daemon) kbCaller(w http.ResponseWriter, r *http.Request) (string, *kb.Store, bool) {
	if !d.requireDB(w) {
		return "", nil, false
	}
	userID := userIDOf(r.Context())
	if userID == "" || userID == "anonymous" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in required")
		return "", nil, false
	}
	return userID, kb.New(d.gdb), true
}

func writeKBErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, kb.ErrNotFound):
		writeError(w, http.StatusNotFound, "kb_not_found", "knowledge base not found")
	case errors.Is(err, kb.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden", "not in this workspace")
	case errors.Is(err, kb.ErrBadInput):
		writeError(w, http.StatusBadRequest, "bad_request", "invalid input")
	default:
		writeError(w, http.StatusInternalServerError, "kb_failed", err.Error())
	}
}

// POST /api/kb {name, owner_scope?}. owner_scope defaults to the caller's own
// user scope; a "team:<id>" is accepted only if the caller belongs to it.
func (d *Daemon) createKB(w http.ResponseWriter, r *http.Request) {
	userID, store, ok := d.kbCaller(w, r)
	if !ok {
		return
	}
	var req struct {
		Name       string `json:"name"`
		OwnerScope string `json:"owner_scope"`
		EmbedModel string `json:"embed_model"`
		Dim        int    `json:"dim"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	scope := kb.Scope(strings.TrimSpace(req.OwnerScope))
	if scope == "" {
		scope = kb.UserScope(userID)
	}
	if _, q := d.kbQuotaFor(r); q != kbQuotaUnlimited {
		if _, _, usedKBs, uerr := store.Usage(r.Context(), userID); uerr == nil {
			if msg := q.overKB(usedKBs); msg != "" {
				writeError(w, http.StatusPaymentRequired, "upgrade_required", msg)
				return
			}
		}
	}
	row, err := store.Create(r.Context(), userID, scope, req.Name, req.EmbedModel, req.Dim)
	if err != nil {
		writeKBErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, kbViewOf(row))
}

// GET /api/kb — every KB the caller's scopes can reach.
func (d *Daemon) listKB(w http.ResponseWriter, r *http.Request) {
	userID, store, ok := d.kbCaller(w, r)
	if !ok {
		return
	}
	rows, err := store.List(r.Context(), userID)
	if err != nil {
		writeKBErr(w, err)
		return
	}
	out := make([]kbView, len(rows))
	for i := range rows {
		out[i] = kbViewOf(&rows[i])
	}
	writeJSON(w, http.StatusOK, map[string]any{"knowledge_bases": out})
}

// GET /api/kb/{kb_id}
func (d *Daemon) getKB(w http.ResponseWriter, r *http.Request) {
	userID, store, ok := d.kbCaller(w, r)
	if !ok {
		return
	}
	row, err := store.Get(r.Context(), userID, chi.URLParam(r, "kb_id"))
	if err != nil {
		writeKBErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, kbViewOf(row))
}

// DELETE /api/kb/{kb_id}
func (d *Daemon) deleteKB(w http.ResponseWriter, r *http.Request) {
	userID, store, ok := d.kbCaller(w, r)
	if !ok {
		return
	}
	kbID := chi.URLParam(r, "kb_id")
	// Resolve + scope-check first, then purge vectors and staged files BEFORE the
	// DB rows go away — otherwise the vectors would be orphaned in the store and
	// the staged files leaked on disk forever.
	row, err := store.Get(r.Context(), userID, kbID)
	if err != nil {
		writeKBErr(w, err)
		return
	}
	d.purgeKBArtifacts(r.Context(), row.OwnerScope, kbID)
	if err := store.Delete(r.Context(), userID, kbID); err != nil {
		writeKBErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

// PATCH /api/kb/{kb_id} {name} — rename a base (scope-checked).
func (d *Daemon) updateKB(w http.ResponseWriter, r *http.Request) {
	userID, store, ok := d.kbCaller(w, r)
	if !ok {
		return
	}
	kbID := chi.URLParam(r, "kb_id")
	var req struct {
		Name string `json:"name"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "name is required")
		return
	}
	if err := store.Rename(r.Context(), userID, kbID, name); err != nil {
		writeKBErr(w, err)
		return
	}
	row, err := store.Get(r.Context(), userID, kbID)
	if err != nil {
		writeKBErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, kbViewOf(row))
}

// purgeKBArtifacts deletes every document's vectors and staged files for a KB —
// called before the KB's DB rows are removed so nothing is orphaned.
func (d *Daemon) purgeKBArtifacts(ctx context.Context, ownerScope, kbID string) {
	if d.gdb == nil {
		return
	}
	var docs []models.KBDocument
	if err := d.gdb.WithContext(ctx).Where("kb_id = ?", kbID).Find(&docs).Error; err != nil {
		return
	}
	for i := range docs {
		d.deleteDocVectors(ctx, ownerScope, kbID, &docs[i])
		if docs[i].SourcePath != "" {
			_ = os.Remove(docs[i].SourcePath)
		}
	}
	// Best-effort: remove the KB's staging directory too.
	if d.cfg != nil {
		_ = os.RemoveAll(filepath.Join(d.cfg.Apps.Root, ".kb-staging", kbID))
	}
}

// GET /api/kb/attached/{app_id} — the KB ids attached to this agent (reverse of
// grants), resolved server-side from the caller's reachable scopes. One call so
// a client's list scales past a handful of bases.
func (d *Daemon) listAttachedKBs(w http.ResponseWriter, r *http.Request) {
	userID, store, ok := d.kbCaller(w, r)
	if !ok {
		return
	}
	appID := chi.URLParam(r, "app_id")
	ids, err := store.GrantedKBs(r.Context(), userID, appID)
	if err != nil {
		writeKBErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"kb_ids": ids})
}

// GET /api/kb/{kb_id}/grants — agents attached to this KB.
func (d *Daemon) listKBGrants(w http.ResponseWriter, r *http.Request) {
	userID, store, ok := d.kbCaller(w, r)
	if !ok {
		return
	}
	grants, err := store.Grants(r.Context(), userID, chi.URLParam(r, "kb_id"))
	if err != nil {
		writeKBErr(w, err)
		return
	}
	apps := make([]string, len(grants))
	for i := range grants {
		apps[i] = grants[i].AppID
	}
	writeJSON(w, http.StatusOK, map[string]any{"app_ids": apps})
}

// PUT /api/kb/{kb_id}/grants {app_ids:[...]} — replaces the attached agent set.
func (d *Daemon) setKBGrants(w http.ResponseWriter, r *http.Request) {
	userID, store, ok := d.kbCaller(w, r)
	if !ok {
		return
	}
	var req struct {
		AppIDs []string `json:"app_ids"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err := store.SetGrants(r.Context(), userID, chi.URLParam(r, "kb_id"), req.AppIDs); err != nil {
		writeKBErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
