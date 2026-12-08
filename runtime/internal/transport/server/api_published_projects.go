package server

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/application/publicapi"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

// mountPublishedProjects registers the creator-side management routes of
// FluxRT-as-a-backend. Called only when public_api.enabled is on.
func (d *Daemon) mountPublishedProjects(r chi.Router) {
	r.Route("/api/published-projects", func(r chi.Router) {
		r.Get("/", d.listPublishedProjects)
		r.Post("/", d.createPublishedProject)
		r.Route("/{project_id}", func(r chi.Router) {
			r.Get("/", d.getPublishedProject)
			r.Patch("/", d.updatePublishedProject)
			r.Delete("/", d.deletePublishedProject)
			r.Get("/keys", d.listPublishedKeys)
			r.Post("/keys", d.createPublishedKey)
			r.Delete("/keys/{key_id}", d.revokePublishedKey)
			r.Get("/users", d.listPublishedUsers)
			r.Patch("/users/{user_id}", d.updatePublishedUser)
			r.Delete("/users/{user_id}", d.deletePublishedUser)
			d.mountPublishedPlans(r)
		})
	})
}

// publishedCaller returns the creator's owner scope. End users and preview
// sockets never manage projects.
func (d *Daemon) publishedCaller(w http.ResponseWriter, r *http.Request) (owner, userID string, st *publicapi.Store, ok bool) {
	userID = userIDOf(r.Context())
	if userID == "" || userID == "anonymous" || strings.HasPrefix(userID, "eu_") || strings.HasPrefix(userID, "preview:") {
		writeError(w, http.StatusForbidden, "forbidden", "an account on this runtime is required")
		return "", "", nil, false
	}
	if d.gdb == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "database not ready")
		return "", "", nil, false
	}
	return "user:" + userID, userID, publicapi.New(d.gdb), true
}

func writePublishedErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, publicapi.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "not found")
	case errors.Is(err, publicapi.ErrBadInput):
		writeError(w, http.StatusBadRequest, "bad_request", "invalid value")
	default:
		writeInternalErr(w, err)
	}
}

// writeInternalErr keeps what failed inside (logs) and tells the caller only that it did.
func writeInternalErr(w http.ResponseWriter, err error) {
	slog.Error("published project: internal error", "err", err)
	writeError(w, http.StatusInternalServerError, "internal", "something went wrong on our side; try again")
}

type publishedProjectView struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Enabled   bool            `json:"enabled"`
	Agents    []string        `json:"agents"`
	Origins   []string        `json:"origins"`
	Settings  json.RawMessage `json:"settings"`
	CreatedAt string          `json:"created_at"`
	UpdatedAt string          `json:"updated_at"`
}

func publishedProjectViewOf(p *models.PublicProject) publishedProjectView {
	v := publishedProjectView{
		ID: p.ID, Name: p.Name, Enabled: p.Enabled, Agents: []string{}, Origins: []string{},
		Settings: json.RawMessage("{}"), CreatedAt: rfc3339(p.CreatedAt), UpdatedAt: rfc3339(p.UpdatedAt),
	}
	_ = json.Unmarshal([]byte(p.Agents), &v.Agents)
	_ = json.Unmarshal([]byte(p.Origins), &v.Origins)
	if json.Valid([]byte(p.Settings)) && p.Settings != "" {
		v.Settings = json.RawMessage(p.Settings)
	}
	return v
}

func (d *Daemon) listPublishedProjects(w http.ResponseWriter, r *http.Request) {
	owner, _, st, ok := d.publishedCaller(w, r)
	if !ok {
		return
	}
	rows, err := st.ListProjects(r.Context(), owner)
	if err != nil {
		writePublishedErr(w, err)
		return
	}
	out := make([]publishedProjectView, 0, len(rows))
	for i := range rows {
		out = append(out, publishedProjectViewOf(&rows[i]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"projects": out})
}

func (d *Daemon) createPublishedProject(w http.ResponseWriter, r *http.Request) {
	owner, userID, st, ok := d.publishedCaller(w, r)
	if !ok {
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	p, err := st.CreateProject(r.Context(), owner, userID, req.Name)
	if err != nil {
		writePublishedErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, publishedProjectViewOf(p))
}

func (d *Daemon) getPublishedProject(w http.ResponseWriter, r *http.Request) {
	owner, _, st, ok := d.publishedCaller(w, r)
	if !ok {
		return
	}
	p, err := st.GetProject(r.Context(), owner, chi.URLParam(r, "project_id"))
	if err != nil {
		writePublishedErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, publishedProjectViewOf(p))
}

func (d *Daemon) updatePublishedProject(w http.ResponseWriter, r *http.Request) {
	owner, userID, st, ok := d.publishedCaller(w, r)
	if !ok {
		return
	}
	var req struct {
		Name     *string          `json:"name"`
		Enabled  *bool            `json:"enabled"`
		Agents   *[]string        `json:"agents"`
		Origins  *[]string        `json:"origins"`
		Settings *json.RawMessage `json:"settings"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	// A creator can only expose agents they can run themselves.
	if req.Agents != nil {
		if len(*req.Agents) > 0 && d.appMgr == nil {
			writeError(w, http.StatusServiceUnavailable, "unavailable", "apps not ready")
			return
		}
		for _, appID := range *req.Agents {
			appID = strings.TrimSpace(appID)
			if appID == "" {
				continue
			}
			app, err := d.appMgr.GetApp(r.Context(), appID)
			if err != nil || !d.appRunnable(r.Context(), app, userID) {
				writeError(w, http.StatusBadRequest, "agent_unavailable", "agent not available: "+appID)
				return
			}
		}
	}
	p, err := st.UpdateProject(r.Context(), owner, chi.URLParam(r, "project_id"), publicapi.ProjectPatch{
		Name: req.Name, Enabled: req.Enabled, Agents: req.Agents, Origins: req.Origins, Settings: req.Settings,
	})
	if err != nil {
		writePublishedErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, publishedProjectViewOf(p))
}

func (d *Daemon) deletePublishedProject(w http.ResponseWriter, r *http.Request) {
	owner, _, st, ok := d.publishedCaller(w, r)
	if !ok {
		return
	}
	pid := chi.URLParam(r, "project_id")
	users, _ := st.ListEndUsers(r.Context(), owner, pid)
	if err := st.DeleteProject(r.Context(), owner, pid); err != nil {
		writePublishedErr(w, err)
		return
	}
	ids := make([]string, 0, len(users))
	for _, u := range users {
		ids = append(ids, u.ID)
	}
	forgetEndUserAccounts(ids)
	w.WriteHeader(http.StatusNoContent)
}

type publishedKeyView struct {
	ID        string  `json:"id"`
	Kind      string  `json:"kind"`
	Prefix    string  `json:"prefix"`
	CreatedAt string  `json:"created_at"`
	RevokedAt *string `json:"revoked_at,omitempty"`
}

func publishedKeyViewOf(k *models.PublicProjectKey) publishedKeyView {
	v := publishedKeyView{ID: k.ID, Kind: k.Kind, Prefix: k.Prefix, CreatedAt: rfc3339(k.CreatedAt)}
	if k.RevokedAt != nil {
		s := rfc3339(*k.RevokedAt)
		v.RevokedAt = &s
	}
	return v
}

func (d *Daemon) listPublishedKeys(w http.ResponseWriter, r *http.Request) {
	owner, _, st, ok := d.publishedCaller(w, r)
	if !ok {
		return
	}
	rows, err := st.ListKeys(r.Context(), owner, chi.URLParam(r, "project_id"))
	if err != nil {
		writePublishedErr(w, err)
		return
	}
	out := make([]publishedKeyView, 0, len(rows))
	for i := range rows {
		out = append(out, publishedKeyViewOf(&rows[i]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"keys": out})
}

// createPublishedKey returns the raw key exactly once.
func (d *Daemon) createPublishedKey(w http.ResponseWriter, r *http.Request) {
	owner, _, st, ok := d.publishedCaller(w, r)
	if !ok {
		return
	}
	var req struct {
		Kind string `json:"kind"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	raw, k, err := st.CreateKey(r.Context(), owner, chi.URLParam(r, "project_id"), strings.TrimSpace(req.Kind))
	if err != nil {
		writePublishedErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"key": raw, "info": publishedKeyViewOf(k)})
}

func (d *Daemon) revokePublishedKey(w http.ResponseWriter, r *http.Request) {
	owner, _, st, ok := d.publishedCaller(w, r)
	if !ok {
		return
	}
	if err := st.RevokeKey(r.Context(), owner, chi.URLParam(r, "project_id"), chi.URLParam(r, "key_id")); err != nil {
		writePublishedErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type publishedUserView struct {
	ID         string  `json:"id"`
	Kind       string  `json:"kind"`
	ExternalID string  `json:"external_id"`
	Email      string  `json:"email,omitempty"`
	Name       string  `json:"name,omitempty"`
	Disabled   bool    `json:"disabled"`
	Plan       string  `json:"plan"`
	PlanUntil  *string `json:"plan_until,omitempty"`
	CreatedAt  string  `json:"created_at"`
	LastSeenAt *string `json:"last_seen_at,omitempty"`
}

func (d *Daemon) listPublishedUsers(w http.ResponseWriter, r *http.Request) {
	owner, _, st, ok := d.publishedCaller(w, r)
	if !ok {
		return
	}
	rows, err := st.ListEndUsers(r.Context(), owner, chi.URLParam(r, "project_id"))
	if err != nil {
		writePublishedErr(w, err)
		return
	}
	out := make([]publishedUserView, 0, len(rows))
	for _, u := range rows {
		v := publishedUserView{ID: u.ID, Kind: u.Kind, ExternalID: u.ExternalID, Email: u.Email, Name: u.Name, Disabled: u.Disabled, Plan: u.PlanKey, CreatedAt: rfc3339(u.CreatedAt)}
		if u.PlanUntil != nil {
			s := rfc3339(*u.PlanUntil)
			v.PlanUntil = &s
		}
		if u.LastSeenAt != nil {
			s := rfc3339(*u.LastSeenAt)
			v.LastSeenAt = &s
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": out})
}

func (d *Daemon) deletePublishedUser(w http.ResponseWriter, r *http.Request) {
	owner, _, st, ok := d.publishedCaller(w, r)
	if !ok {
		return
	}
	if err := st.DeleteEndUser(r.Context(), owner, chi.URLParam(r, "project_id"), chi.URLParam(r, "user_id")); err != nil {
		writePublishedErr(w, err)
		return
	}
	forgetEndUserAccounts([]string{chi.URLParam(r, "user_id")})
	w.WriteHeader(http.StatusNoContent)
}

func (d *Daemon) updatePublishedUser(w http.ResponseWriter, r *http.Request) {
	owner, _, st, ok := d.publishedCaller(w, r)
	if !ok {
		return
	}
	var req struct {
		Disabled *bool `json:"disabled"`
		SignOut  bool  `json:"sign_out"`
	}
	if err := readJSON(r, &req); err != nil || (req.Disabled == nil && !req.SignOut) {
		writeError(w, http.StatusBadRequest, "bad_request", "disabled or sign_out is required")
		return
	}
	if req.Disabled == nil {
		if err := st.EndTokens(r.Context(), owner, chi.URLParam(r, "project_id"), chi.URLParam(r, "user_id")); err != nil {
			writePublishedErr(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err := st.SetEndUserDisabled(r.Context(), owner, chi.URLParam(r, "project_id"), chi.URLParam(r, "user_id"), *req.Disabled); err != nil {
		writePublishedErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
