package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/identity"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

type identityView struct {
	ID         string           `json:"id"`
	Handle     string           `json:"handle"`
	Name       string           `json:"name"`
	Title      string           `json:"title,omitempty"`
	Avatar     string           `json:"avatar,omitempty"`
	Bio        string           `json:"bio,omitempty"`
	AppID      string           `json:"app_id"`
	AgentID    string           `json:"agent_id,omitempty"`
	Model      string           `json:"model,omitempty"`
	Mode       string           `json:"mode,omitempty"`
	IsDefault  bool             `json:"is_default"`
	OwnerScope string           `json:"owner_scope"`
	Archived   bool             `json:"archived"`
	CreatedAt  string           `json:"created_at"`
	Brief      string           `json:"brief,omitempty"`
	Mission    string           `json:"mission,omitempty"`
	JobAnswers json.RawMessage  `json:"job_answers,omitempty"`
	Persona    *identityPersona `json:"persona,omitempty"`
}

type identityPersona struct {
	Title    string                            `json:"title,omitempty"`
	Tagline  string                            `json:"tagline,omitempty"`
	Greeting string                            `json:"greeting,omitempty"`
	Bio      string                            `json:"bio,omitempty"`
	Skills   []string                          `json:"skills,omitempty"`
	Tools    []schema.IdentityTool             `json:"tools,omitempty"`
	JobSheet []schema.JobQuestion              `json:"job_sheet,omitempty"`
	I18n     map[string]schema.AppIdentityI18n `json:"i18n,omitempty"`
}

func personaOf(def *schema.AppDefinition) *identityPersona {
	if def == nil {
		return nil
	}
	id := def.App.Identity
	if id == nil {
		return nil
	}
	p := &identityPersona{Title: strings.TrimSpace(id.Title), Tagline: strings.TrimSpace(id.Tagline), Greeting: strings.TrimSpace(id.Greeting), Bio: strings.TrimSpace(id.Bio), Skills: id.Skills, Tools: id.Tools, JobSheet: id.JobSheet}
	for loc, tr := range id.I18n {
		if tr.Title == "" && tr.Tagline == "" && tr.Greeting == "" && tr.Bio == "" && len(tr.Skills) == 0 && len(tr.Tools) == 0 && len(tr.JobSheet) == 0 {
			continue
		}
		if p.I18n == nil {
			p.I18n = map[string]schema.AppIdentityI18n{}
		}
		p.I18n[loc] = tr
	}
	if p.Title == "" && p.Tagline == "" && p.Greeting == "" && p.Bio == "" && len(p.Skills) == 0 && len(p.Tools) == 0 && len(p.JobSheet) == 0 && p.I18n == nil {
		return nil
	}
	return p
}

func identityViewOf(m *models.AgentIdentity) identityView {
	return identityView{
		ID: m.ID, Handle: m.Handle, Name: m.Name, Title: m.Title, Avatar: m.Avatar, Bio: m.Bio,
		AppID: m.AppID, AgentID: m.AgentID, Model: m.Model, Mode: m.Mode, IsDefault: m.IsDefault,
		OwnerScope: m.OwnerScope, Archived: m.ArchivedAt != nil,
		CreatedAt: m.CreatedAt.UTC().Format(time.RFC3339),
		Brief:     m.Brief, Mission: m.Mission, JobAnswers: rawSheet(m.JobAnswers),
	}
}

func rawSheet(s string) json.RawMessage {
	if strings.TrimSpace(s) == "" || !json.Valid([]byte(s)) {
		return nil
	}
	return json.RawMessage(s)
}

func (d *Daemon) identityCaller(w http.ResponseWriter, r *http.Request) (string, *identity.Store, bool) {
	if !d.requireDB(w) {
		return "", nil, false
	}
	userID := userIDOf(r.Context())
	if userID == "" || userID == "anonymous" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in required")
		return "", nil, false
	}
	return userID, identity.New(d.gdb), true
}

func writeIdentityErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, identity.ErrNotFound):
		writeError(w, http.StatusNotFound, "identity_not_found", "identity not found")
	case errors.Is(err, identity.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden", "not in this workspace")
	case errors.Is(err, identity.ErrHandleTaken):
		writeError(w, http.StatusConflict, "handle_taken", "this handle is already used in this workspace")
	case errors.Is(err, identity.ErrBadInput):
		writeError(w, http.StatusBadRequest, "bad_request", "invalid identity")
	default:
		writeError(w, http.StatusInternalServerError, "identity_failed", err.Error())
	}
}

func (d *Daemon) identityApps(ctx context.Context, userID string) []appmgr.App {
	if d.appMgr == nil {
		return nil
	}
	apps, err := d.appMgr.List(ctx, false)
	if err != nil {
		return nil
	}
	inChannel := map[string]bool{}
	for i := range apps {
		a := apps[i]
		if !a.Enabled || !d.appIsChannel(ctx, a.AppID) || !d.appVisible(ctx, &a, userID) {
			continue
		}
		if def, derr := d.appMgr.GetManifest(ctx, a.AppID); derr == nil && def != nil && def.Channel != nil {
			for _, m := range def.Channel.Members {
				inChannel[m.AppID] = true
			}
		}
	}
	out := make([]appmgr.App, 0, len(apps))
	for i := range apps {
		a := apps[i]
		if !a.Enabled || (a.Hidden && !inChannel[a.AppID]) || !d.appVisible(ctx, &a, userID) {
			continue
		}
		if a.Visibility == appmgr.VisibilityDebug || d.appIsChannel(ctx, a.AppID) {
			continue
		}
		out = append(out, a)
	}
	return out
}

// ensureDefaultIdentities seeds the default identity of each app the user
// reaches; with only, of that one app alone.
func (d *Daemon) ensureDefaultIdentities(ctx context.Context, userID string, store *identity.Store, only ...string) error {
	var apps []identity.AppDefault
	for _, a := range d.identityApps(ctx, userID) {
		if len(only) > 0 && !slices.Contains(only, a.AppID) {
			continue
		}
		def := identity.AppDefault{AppID: a.AppID, AppName: a.Name}
		if a.ShortName != "" {
			def.AppName = a.ShortName
		}
		if m, merr := d.appMgr.GetManifest(ctx, a.AppID); merr == nil && m != nil && m.App.Identity != nil {
			id := m.App.Identity
			def.Name, def.Handle, def.Avatar = strings.TrimSpace(id.Name), id.Handle, id.Avatar
		}
		apps = append(apps, def)
	}
	if len(apps) == 0 {
		return nil
	}
	return store.EnsureDefaults(ctx, userID, apps)
}

func (d *Daemon) listIdentities(w http.ResponseWriter, r *http.Request) {
	userID, store, ok := d.identityCaller(w, r)
	if !ok {
		return
	}
	if err := d.ensureDefaultIdentities(r.Context(), userID, store); err != nil && d.logger != nil {
		d.logger.Warn("identities: default seeding failed", "user", userID, "err", err.Error())
	}
	q := strings.ToLower(r.URL.Query().Get("archived"))
	rows, err := store.List(r.Context(), userID, q == "1" || q == "true")
	if err != nil {
		writeIdentityErr(w, err)
		return
	}
	out := make([]identityView, len(rows))
	personas := map[string]*identityPersona{}
	for i := range rows {
		out[i] = identityViewOf(&rows[i])
		appID := rows[i].AppID
		p, seen := personas[appID]
		if !seen && d.appMgr != nil {
			if def, err := d.appMgr.GetManifest(r.Context(), appID); err == nil {
				p = personaOf(def)
			}
			personas[appID] = p
		}
		out[i].Persona = p
	}
	writeJSON(w, http.StatusOK, map[string]any{"identities": out})
}

type createIdentityRequest struct {
	Handle     string `json:"handle"`
	Name       string `json:"name"`
	Title      string `json:"title"`
	Avatar     string `json:"avatar"`
	Bio        string `json:"bio"`
	AppID      string `json:"app_id"`
	AgentID    string `json:"agent_id"`
	Model      string `json:"model"`
	Mode       string `json:"mode"`
	OwnerScope string `json:"owner_scope"`
}

func (d *Daemon) createIdentity(w http.ResponseWriter, r *http.Request) {
	userID, store, ok := d.identityCaller(w, r)
	if !ok {
		return
	}
	var req createIdentityRequest
	if err := readJSONLenient(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	appID := strings.TrimSpace(req.AppID)
	allowed := false
	for _, a := range d.identityApps(r.Context(), userID) {
		if a.AppID == appID {
			allowed = true
			break
		}
	}
	if !allowed {
		writeError(w, http.StatusBadRequest, "unknown_app", "this app is not available as an agent in your workspace")
		return
	}
	scope := strings.TrimSpace(req.OwnerScope)
	if scope == "" {
		scope = identity.UserScope(userID)
	}
	row, err := store.Create(r.Context(), userID, scope, identity.Input{
		Handle: req.Handle, Name: req.Name, Title: req.Title, Avatar: req.Avatar, Bio: req.Bio,
		AppID: appID, AgentID: req.AgentID, Model: req.Model, Mode: req.Mode,
	})
	if err != nil {
		writeIdentityErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, identityViewOf(row))
}

type patchIdentityRequest struct {
	Name       *string                 `json:"name"`
	Title      *string                 `json:"title"`
	Avatar     *string                 `json:"avatar"`
	Bio        *string                 `json:"bio"`
	Model      *string                 `json:"model"`
	Mode       *string                 `json:"mode"`
	Brief      *string                 `json:"brief"`
	Mission    *string                 `json:"mission"`
	JobAnswers map[string]*sheetAnswer `json:"job_answers"`
}

func (d *Daemon) updateIdentity(w http.ResponseWriter, r *http.Request) {
	userID, store, ok := d.identityCaller(w, r)
	if !ok {
		return
	}
	var req patchIdentityRequest
	if err := readJSONLenient(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	patch := identity.Patch{
		Name: req.Name, Title: req.Title, Avatar: req.Avatar, Bio: req.Bio, Model: req.Model, Mode: req.Mode,
	}
	if req.Brief != nil {
		if len([]rune(*req.Brief)) > maxBriefText {
			writeError(w, http.StatusBadRequest, "brief_too_long", "instructions are too long")
			return
		}
		patch.Brief = req.Brief
	}
	if req.Mission != nil {
		if len([]rune(*req.Mission)) > maxSheetText {
			writeError(w, http.StatusBadRequest, "mission_too_long", "the mission is too long")
			return
		}
		patch.Mission = req.Mission
	}
	if req.JobAnswers != nil {
		current, err := store.Get(r.Context(), userID, chi.URLParam(r, "identity_id"))
		if err != nil {
			writeIdentityErr(w, err)
			return
		}
		merged, err := mergeSheet(current.JobAnswers, req.JobAnswers)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_answers", err.Error())
			return
		}
		patch.JobAnswers = &merged
	}
	row, err := store.Update(r.Context(), userID, chi.URLParam(r, "identity_id"), patch)
	if err != nil {
		writeIdentityErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, identityViewOf(row))
}

func (d *Daemon) archiveIdentity(w http.ResponseWriter, r *http.Request) {
	d.setIdentityArchived(w, r, true)
}

func (d *Daemon) unarchiveIdentity(w http.ResponseWriter, r *http.Request) {
	d.setIdentityArchived(w, r, false)
}

func (d *Daemon) setIdentityArchived(w http.ResponseWriter, r *http.Request, archived bool) {
	userID, store, ok := d.identityCaller(w, r)
	if !ok {
		return
	}
	row, err := store.SetArchived(r.Context(), userID, chi.URLParam(r, "identity_id"), archived)
	if err != nil {
		writeIdentityErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, identityViewOf(row))
}

func (d *Daemon) resolveIdentity(w http.ResponseWriter, r *http.Request) {
	userID, store, ok := d.identityCaller(w, r)
	if !ok {
		return
	}
	row, err := store.Resolve(r.Context(), userID, chi.URLParam(r, "handle"))
	if err != nil {
		writeIdentityErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, identityViewOf(row))
}

func (d *Daemon) resolveIdentityTarget(ctx context.Context, userID, handle string) (string, string, error) {
	if d.gdb == nil {
		return "", "", identity.ErrNotFound
	}
	row, err := identity.New(d.gdb).Resolve(ctx, userID, handle)
	if err != nil {
		return "", "", err
	}
	return row.AppID, row.AgentID, nil
}
