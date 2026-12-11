package server

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

// removeApp retires an app for its owner without erasing anything: the app is
// disabled and marked removed, so it leaves every list and cannot be used or
// re-enabled from the client, while its bundle, sessions and files stay on disk.
func (d *Daemon) removeApp(w http.ResponseWriter, r *http.Request) {
	if !d.requireAppOwner(w, r) {
		return
	}
	appID := chi.URLParam(r, "app_id")
	if d.gdb == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "app store offline")
		return
	}
	if err := d.appMgr.Disable(r.Context(), appID); err != nil {
		writeError(w, appMgrErrStatus(err), "remove_failed", err.Error())
		return
	}
	now := time.Now().UTC()
	if err := d.gdb.WithContext(r.Context()).Model(&models.App{}).
		Where("app_id = ?", appID).Update("removed_at", &now).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "db", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"app_id": appID, "removed": true})
}

func (d *Daemon) appInactive(ctx context.Context, appID string) bool {
	if d.gdb == nil || appID == "" {
		return false
	}
	var n int64
	d.gdb.WithContext(ctx).Model(&models.App{}).Where("app_id = ? AND (enabled = ? OR removed_at IS NOT NULL)", appID, false).Count(&n)
	return n > 0
}

func (d *Daemon) appRemoved(ctx context.Context, appID string) bool {
	if d.gdb == nil || appID == "" {
		return false
	}
	var n int64
	d.gdb.WithContext(ctx).Model(&models.App{}).Where("app_id = ? AND removed_at IS NOT NULL", appID).Count(&n)
	return n > 0
}

// hideRetiredChannelSessions drops the member sessions of channels that are
// archived (disabled) or removed, so an agent's history only shows work from
// live channels. The sessions themselves are untouched.
func (d *Daemon) hideRetiredChannelSessions(ctx context.Context, in []sessionSummary) []sessionSummary {
	if d.gdb == nil || d.appMgr == nil || len(in) == 0 {
		return in
	}
	ids := make([]string, 0, len(in))
	for _, s := range in {
		ids = append(ids, s.SessionID)
	}
	var rows []models.ChannelMemberSession
	if err := d.gdb.WithContext(ctx).Where("member_session IN ?", ids).Find(&rows).Error; err != nil || len(rows) == 0 {
		return in
	}
	retiredChannel := map[string]bool{}
	hidden := map[string]bool{}
	for _, row := range rows {
		retired, seen := retiredChannel[row.ChannelSession]
		if !seen {
			retired = d.channelSessionRetired(ctx, row.ChannelSession)
			retiredChannel[row.ChannelSession] = retired
		}
		if retired {
			hidden[row.MemberSession] = true
		}
	}
	if len(hidden) == 0 {
		return in
	}
	out := in[:0]
	for _, s := range in {
		if !hidden[s.SessionID] {
			out = append(out, s)
		}
	}
	return out
}

func (d *Daemon) channelSessionRetired(ctx context.Context, channelSession string) bool {
	_, chanApp, err := d.sessionOwnerApp(channelSession)
	if err != nil || chanApp == "" {
		return false
	}
	app, err := d.appMgr.GetApp(ctx, chanApp)
	if err != nil || app == nil {
		return false
	}
	return !app.Enabled || d.appRemoved(ctx, chanApp)
}

var channelBlockRe = regexp.MustCompile(`(?m)^channel:`)

// appIsChannel tells whether an app is a channel, even while disabled: a
// disabled app is not loaded in memory, so its kept bundle is read instead.
func (d *Daemon) appIsChannel(ctx context.Context, appID string) bool {
	if def, err := d.appMgr.GetManifest(ctx, appID); err == nil && def != nil {
		return def.Channel != nil
	}
	if d.cfg == nil || d.cfg.Apps.Root == "" {
		return false
	}
	raw, err := os.ReadFile(filepath.Join(d.cfg.Apps.Root, appID, "app.yaml"))
	if err != nil {
		return false
	}
	return channelBlockRe.Match(raw)
}

// threadWorkdir returns the workdir a thread of parentSid must share. The
// parent must be the caller's own session of the same channel app.
func (d *Daemon) threadWorkdir(ctx context.Context, appID, parentSid string) (string, error) {
	state, err := d.requireOwnedSession(ctx, parentSid)
	if err != nil {
		return "", err
	}
	state.RLock()
	parentApp, wd := state.AppID, state.Workdir
	state.RUnlock()
	if parentApp != appID {
		return "", fmt.Errorf("thread parent belongs to another app")
	}
	if !d.appIsChannel(ctx, appID) {
		return "", fmt.Errorf("threads are only available in channels")
	}
	if wd == "" {
		return "", fmt.Errorf("thread parent has no workdir")
	}
	return wd, nil
}
