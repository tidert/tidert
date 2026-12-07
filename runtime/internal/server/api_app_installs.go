package server

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/appmgr"
	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm/clause"
)

func (d *Daemon) ensureJoined(ctx context.Context, app *appmgr.App, userID string) error {
	return d.ensureJoinedFrom(ctx, app, userID, "direct")
}

func (d *Daemon) ensureJoinedFrom(ctx context.Context, app *appmgr.App, userID, source string) error {
	if app == nil || userID == "" || userID == "anonymous" {
		return fmt.Errorf("invalid join request")
	}
	if !d.appVisible(ctx, app, userID) {
		return errAppNotVisible
	}
	if d.gdb == nil {
		return fmt.Errorf("database not ready")
	}
	row := models.AppInstall{
		AppID:           app.AppID,
		UserID:          userID,
		Status:          "active",
		Source:          source,
		ManifestVersion: app.Version,
	}
	return d.gdb.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "app_id"}, {Name: "user_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"status", "manifest_version", "updated_at"}),
	}).Create(&row).Error
}

var errAppNotVisible = fmt.Errorf("app not visible to you")

func (d *Daemon) joinApp(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "app_id")
	userID := userIDOf(r.Context())
	if userID == "" || userID == "anonymous" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in required")
		return
	}
	app, err := d.appMgr.GetApp(r.Context(), appID)
	if err != nil {
		writeError(w, appMgrErrStatus(err), "app_not_found", err.Error())
		return
	}
	if d.hiddenFromCaller(r.Context(), userID, appID) {
		writeError(w, http.StatusNotFound, "app_not_found", "app \""+appID+"\" is not available")
		return
	}
	if err := d.ensureJoined(r.Context(), app, userID); err != nil {
		if err == errAppNotVisible {
			writeError(w, http.StatusForbidden, "forbidden", "app not visible to you")
			return
		}
		writeError(w, http.StatusInternalServerError, "join_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"app_id": appID,
		"joined": true,
	})
}

func (d *Daemon) leaveApp(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "app_id")
	userID := userIDOf(r.Context())
	if userID == "" || userID == "anonymous" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in required")
		return
	}
	if d.gdb == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "database not ready")
		return
	}
	if err := d.gdb.WithContext(r.Context()).
		Model(&models.AppInstall{}).
		Where("app_id = ? AND user_id = ?", appID, userID).
		Updates(map[string]any{"status": "revoked", "updated_at": time.Now().UTC()}).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "leave_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"app_id": appID,
		"left":   true,
	})
}

func (d *Daemon) teamAgentIDs(ctx context.Context, userID string) ([]string, error) {
	ids, _, err := d.teamAgents(ctx, userID)
	return ids, err
}

func (d *Daemon) teamAgents(ctx context.Context, userID string) ([]string, []string, error) {
	var rows []models.AppInstall
	var marked int64
	if err := d.gdb.WithContext(ctx).Model(&models.AppInstall{}).
		Where("user_id = ? AND app_id = ?", userID, teamHistoryMarker).Count(&marked).Error; err != nil {
		return nil, nil, err
	}
	if marked == 0 {
		d.joinAgentsAlreadyUsed(ctx, userID)
		_ = d.gdb.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).
			Create(&models.AppInstall{AppID: teamHistoryMarker, UserID: userID, Status: "marker", Source: "history"}).Error
	}
	if err := d.gdb.WithContext(ctx).Where("user_id = ?", userID).Find(&rows).Error; err != nil {
		return nil, nil, err
	}
	ids := make([]string, 0, len(rows))
	seen := map[string]bool{}
	add := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	joined := map[string]bool{}
	for _, r := range rows {
		if r.Status == "active" {
			add(r.AppID)
			joined[r.AppID] = true
		}
	}
	pinned := map[string]bool{}
	removable := func() []string {
		out := []string{}
		for _, id := range ids {
			if joined[id] && !pinned[id] {
				out = append(out, id)
			}
		}
		return out
	}
	apps, err := d.appMgr.List(ctx, false)
	if err != nil {
		return ids, removable(), nil
	}
	draft := map[string]bool{}
	for _, a := range apps {
		if a.Visibility == appmgr.VisibilityDebug {
			draft[a.AppID] = true
		}
	}
	for _, a := range apps {
		if a.OwnerUserID != userID {
			continue
		}
		if a.Channel {
			if def := d.manifestOrNil(ctx, a.AppID); def != nil && def.Channel != nil {
				for _, m := range def.Channel.Members {
					add(m.AppID)
					pinned[m.AppID] = true
				}
			}
			continue
		}
		if !a.Background {
			add(a.AppID)
			pinned[a.AppID] = true
		}
	}
	kept := ids[:0]
	for _, id := range ids {
		if !draft[id] {
			kept = append(kept, id)
		}
	}
	ids = kept
	return ids, removable(), nil
}

const teamHistoryMarker = "_team_history_"

func (d *Daemon) joinAgentsAlreadyUsed(ctx context.Context, userID string) {
	summaries, err := d.walkSessionMeta("", userID)
	if err != nil {
		return
	}
	seen := map[string]bool{}
	for _, s := range summaries {
		if s.AppID == "" || seen[s.AppID] {
			continue
		}
		seen[s.AppID] = true
		app, err := d.appMgr.GetApp(ctx, s.AppID)
		if err != nil || app == nil || app.Channel || app.Background || app.Visibility == appmgr.VisibilityDebug {
			continue
		}
		if err := d.ensureJoinedFrom(ctx, app, userID, "history"); err != nil && d.logger != nil {
			d.logger.Warn("team: joining an agent already used failed", "app", s.AppID, "err", err.Error())
		}
	}
}

func (d *Daemon) listTeamAgents(w http.ResponseWriter, r *http.Request) {
	userID := userIDOf(r.Context())
	if userID == "" || userID == "anonymous" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in required")
		return
	}
	if d.gdb == nil || d.appMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "not ready")
		return
	}
	ids, removable, err := d.teamAgents(r.Context(), userID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "team_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"app_ids": ids, "removable": removable, "offered": d.agentsOffered(r.Context(), userID, ids)})
}
