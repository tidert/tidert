package server

import (
	"context"
	"slices"

	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

func (d *Daemon) isTeamMember(ctx context.Context, teamID, userID string) bool {
	if teamID == "" || userID == "" || userID == "anonymous" || d.gdb == nil {
		return false
	}
	var row models.TeamMember
	err := d.gdb.WithContext(ctx).
		Where("team_id = ? AND user_id = ? AND status = ?", teamID, userID, "active").
		First(&row).Error
	return err == nil
}

func (d *Daemon) isTeamOwner(ctx context.Context, teamID, userID string) bool {
	if teamID == "" || userID == "" || userID == "anonymous" || d.gdb == nil {
		return false
	}
	var team models.Team
	err := d.gdb.WithContext(ctx).First(&team, "id = ?", teamID).Error
	if err != nil {
		return false
	}
	if team.OwnerUserID == userID {
		return true
	}
	var row models.TeamMember
	err = d.gdb.WithContext(ctx).
		Where("team_id = ? AND user_id = ? AND role = ? AND status = ?", teamID, userID, "owner", "active").
		First(&row).Error
	return err == nil
}

// appVisible extends appmgr.VisibleToCaller with team-shared production
// apps - the one rule that needs a DB round-trip, so it can't live in the
// pure appmgr package.
func (d *Daemon) appVisible(ctx context.Context, app *appmgr.App, userID string) bool {
	if app == nil {
		return false
	}
	// A host application's users see the apps of that host and no other.
	if is := d.hostIssuer(userID); is != nil {
		return slices.Contains(is.Apps, app.AppID)
	}
	if appmgr.VisibleToCaller(app, userID) {
		return true
	}
	if e, ok := embedUserByID(userID); ok && e.allows(app.AppID) && (app.OwnerUserID == "" || app.OwnerUserID == e.Owner) {
		return true
	}
	vis := app.Visibility
	if vis == "" {
		vis = appmgr.VisibilityProduction
	}
	if vis != appmgr.VisibilityProduction || app.TeamID == "" {
		return false
	}
	return d.isTeamMember(ctx, app.TeamID, userID)
}

// appRunnable mirrors appmgr.RunnableByCaller (= VisibleToCaller) but through
// the team-aware appVisible check - the gate for creating a session.
func (d *Daemon) appRunnable(ctx context.Context, app *appmgr.App, userID string) bool {
	return d.appVisible(ctx, app, userID)
}
