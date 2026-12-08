package server

import (
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

type teamView struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	OwnerUserID string `json:"owner_user_id"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

func teamViewFromRow(t *models.Team) teamView {
	return teamView{
		ID:          t.ID,
		Name:        t.Name,
		OwnerUserID: t.OwnerUserID,
		CreatedAt:   t.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:   t.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

type teamMemberView struct {
	UserID    string `json:"user_id"`
	Role      string `json:"role"`
	Status    string `json:"status"`
	InvitedBy string `json:"invited_by,omitempty"`
	CreatedAt string `json:"created_at"`
}

func teamMemberViewFromRow(m *models.TeamMember) teamMemberView {
	return teamMemberView{
		UserID:    m.UserID,
		Role:      m.Role,
		Status:    m.Status,
		InvitedBy: m.InvitedBy,
		CreatedAt: m.CreatedAt.UTC().Format(time.RFC3339),
	}
}

func (d *Daemon) requireDB(w http.ResponseWriter) bool {
	if d.gdb == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "database not ready")
		return false
	}
	return true
}

// createTeam: POST /api/teams {name}. Gated the same as app edits -
// creating a team is how a paid plan shares published apps beyond its owner.
func (d *Daemon) createTeam(w http.ResponseWriter, r *http.Request) {
	if !d.requireDB(w) {
		return
	}
	userID := userIDOf(r.Context())
	if userID == "" || userID == "anonymous" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in required")
		return
	}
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
	now := time.Now().UTC()
	team := models.Team{
		ID:          uuid.NewString(),
		Name:        name,
		OwnerUserID: userID,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := d.gdb.WithContext(r.Context()).Create(&team).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "create_failed", err.Error())
		return
	}
	member := models.TeamMember{
		TeamID:    team.ID,
		UserID:    userID,
		Role:      "owner",
		Status:    "active",
		InvitedBy: userID,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := d.gdb.WithContext(r.Context()).Create(&member).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "create_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, teamViewFromRow(&team))
}

// listMyTeams: GET /api/teams - teams the caller owns or is an active member of.
func (d *Daemon) listMyTeams(w http.ResponseWriter, r *http.Request) {
	if !d.requireDB(w) {
		return
	}
	userID := userIDOf(r.Context())
	if userID == "" || userID == "anonymous" {
		writeJSON(w, http.StatusOK, map[string]any{"teams": []teamView{}})
		return
	}
	var memberships []models.TeamMember
	if err := d.gdb.WithContext(r.Context()).
		Where("user_id = ? AND status = ?", userID, "active").
		Find(&memberships).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "list_failed", err.Error())
		return
	}
	teamIDs := make([]string, 0, len(memberships))
	for _, m := range memberships {
		teamIDs = append(teamIDs, m.TeamID)
	}
	var teams []models.Team
	q := d.gdb.WithContext(r.Context())
	if len(teamIDs) > 0 {
		q = q.Where("owner_user_id = ? OR id IN ?", userID, teamIDs)
	} else {
		q = q.Where("owner_user_id = ?", userID)
	}
	if err := q.Order("created_at").Find(&teams).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "list_failed", err.Error())
		return
	}
	out := make([]teamView, 0, len(teams))
	for i := range teams {
		out = append(out, teamViewFromRow(&teams[i]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"teams": out})
}

// getTeam: GET /api/teams/{team_id} - 404 if caller isn't owner/member.
func (d *Daemon) getTeam(w http.ResponseWriter, r *http.Request) {
	if !d.requireDB(w) {
		return
	}
	teamID := chi.URLParam(r, "team_id")
	userID := userIDOf(r.Context())
	var team models.Team
	if err := d.gdb.WithContext(r.Context()).First(&team, "id = ?", teamID).Error; err != nil {
		writeError(w, http.StatusNotFound, "team_not_found", "team \""+teamID+"\" not found")
		return
	}
	if team.OwnerUserID != userID && !d.isTeamMember(r.Context(), teamID, userID) {
		writeError(w, http.StatusNotFound, "team_not_found", "team \""+teamID+"\" not found")
		return
	}
	writeJSON(w, http.StatusOK, teamViewFromRow(&team))
}

// deleteTeam: DELETE /api/teams/{team_id} - owner only.
func (d *Daemon) deleteTeam(w http.ResponseWriter, r *http.Request) {
	if !d.requireDB(w) {
		return
	}
	teamID := chi.URLParam(r, "team_id")
	userID := userIDOf(r.Context())
	var team models.Team
	if err := d.gdb.WithContext(r.Context()).First(&team, "id = ?", teamID).Error; err != nil {
		writeError(w, http.StatusNotFound, "team_not_found", "team \""+teamID+"\" not found")
		return
	}
	if team.OwnerUserID != userID {
		writeError(w, http.StatusForbidden, "forbidden", "only the team owner can delete it")
		return
	}
	if err := d.gdb.WithContext(r.Context()).Where("team_id = ?", teamID).Delete(&models.TeamMember{}).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "delete_failed", err.Error())
		return
	}
	if err := d.gdb.WithContext(r.Context()).Delete(&team).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "delete_failed", err.Error())
		return
	}
	// Apps shared with a deleted team fall back to owner-only - never leave
	// a dangling team_id that would silently make an app unreachable by
	// anyone but its owner without a visible reason.
	if err := d.gdb.WithContext(r.Context()).
		Model(&models.App{}).
		Where("team_id = ?", teamID).
		Update("team_id", "").Error; err != nil {
		writeError(w, http.StatusInternalServerError, "delete_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// listTeamMembers: GET /api/teams/{team_id}/members - owner or member.
func (d *Daemon) listTeamMembers(w http.ResponseWriter, r *http.Request) {
	if !d.requireDB(w) {
		return
	}
	teamID := chi.URLParam(r, "team_id")
	userID := userIDOf(r.Context())
	var team models.Team
	if err := d.gdb.WithContext(r.Context()).First(&team, "id = ?", teamID).Error; err != nil {
		writeError(w, http.StatusNotFound, "team_not_found", "team \""+teamID+"\" not found")
		return
	}
	if team.OwnerUserID != userID && !d.isTeamMember(r.Context(), teamID, userID) {
		writeError(w, http.StatusNotFound, "team_not_found", "team \""+teamID+"\" not found")
		return
	}
	var members []models.TeamMember
	if err := d.gdb.WithContext(r.Context()).
		Where("team_id = ?", teamID).
		Order("created_at").
		Find(&members).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "list_failed", err.Error())
		return
	}
	out := make([]teamMemberView, 0, len(members))
	for i := range members {
		out = append(out, teamMemberViewFromRow(&members[i]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"members": out})
}

// addTeamMember: POST /api/teams/{team_id}/members {user_id} - owner only.
// MVP: adds directly as an active member, no invite/accept step.
func (d *Daemon) addTeamMember(w http.ResponseWriter, r *http.Request) {
	if !d.requireDB(w) {
		return
	}
	teamID := chi.URLParam(r, "team_id")
	userID := userIDOf(r.Context())
	if !d.isTeamOwner(r.Context(), teamID, userID) {
		writeError(w, http.StatusForbidden, "forbidden", "only the team owner can add members")
		return
	}
	var req struct {
		UserID string `json:"user_id"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	newMemberID := strings.TrimSpace(req.UserID)
	if newMemberID == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "user_id is required")
		return
	}
	now := time.Now().UTC()
	member := models.TeamMember{
		TeamID:    teamID,
		UserID:    newMemberID,
		Role:      "member",
		Status:    "active",
		InvitedBy: userID,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := d.gdb.WithContext(r.Context()).
		Where(models.TeamMember{TeamID: teamID, UserID: newMemberID}).
		FirstOrCreate(&member).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "add_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, teamMemberViewFromRow(&member))
}

// removeTeamMember: DELETE /api/teams/{team_id}/members/{user_id} - the
// team owner may remove anyone; any member may remove themselves (leave).
func (d *Daemon) removeTeamMember(w http.ResponseWriter, r *http.Request) {
	if !d.requireDB(w) {
		return
	}
	teamID := chi.URLParam(r, "team_id")
	targetUserID := chi.URLParam(r, "user_id")
	userID := userIDOf(r.Context())
	if userID != targetUserID && !d.isTeamOwner(r.Context(), teamID, userID) {
		writeError(w, http.StatusForbidden, "forbidden", "only the team owner can remove other members")
		return
	}
	if err := d.gdb.WithContext(r.Context()).
		Where("team_id = ? AND user_id = ?", teamID, targetUserID).
		Delete(&models.TeamMember{}).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "remove_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// shareAppWithTeam: POST /api/apps/{app_id}/share {team_id} - owner-only,
// empty team_id clears the share.
func (d *Daemon) shareAppWithTeam(w http.ResponseWriter, r *http.Request) {
	if !d.requireDB(w) {
		return
	}
	if !d.requireAppOwner(w, r) {
		return
	}
	appID := chi.URLParam(r, "app_id")
	userID := userIDOf(r.Context())
	var req struct {
		TeamID string `json:"team_id"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	teamID := strings.TrimSpace(req.TeamID)
	if teamID != "" && !d.isTeamOwner(r.Context(), teamID, userID) {
		writeError(w, http.StatusForbidden, "forbidden", "you must own the target team to share with it")
		return
	}
	if err := d.gdb.WithContext(r.Context()).
		Model(&models.App{}).
		Where("app_id = ?", appID).
		Update("team_id", teamID).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "share_failed", err.Error())
		return
	}
	d.forgetApp(appID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "app_id": appID, "team_id": teamID})
}
