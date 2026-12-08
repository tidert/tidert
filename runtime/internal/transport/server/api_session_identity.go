package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/application/identity"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

var (
	errIdentityOtherApp = errors.New("identity belongs to another agent")
	errSessionBoundElse = errors.New("session already speaks as another agent")
)

func (d *Daemon) bindSessionIdentity(ctx context.Context, sessionID, appID, userID, handle string, force bool) error {
	if d.gdb == nil || sessionID == "" || userID == "" {
		return identity.ErrNotFound
	}
	defer d.identityVars.Delete(sessionID)
	id, err := identity.New(d.gdb).Resolve(ctx, userID, handle)
	if err != nil {
		return err
	}
	if id.AppID != appID {
		return errIdentityOtherApp
	}
	var existing []models.SessionIdentity
	if err := d.gdb.WithContext(ctx).Where("session_id = ?", sessionID).Limit(1).Find(&existing).Error; err != nil {
		return err
	}
	if len(existing) > 0 {
		if existing[0].UserID != userID {
			return identity.ErrForbidden
		}
		if existing[0].IdentityID == id.ID {
			return nil
		}
		if !force {
			return errSessionBoundElse
		}
		return d.gdb.WithContext(ctx).Model(&models.SessionIdentity{}).Where("session_id = ?", sessionID).
			Updates(map[string]any{"identity_id": id.ID, "app_id": appID}).Error
	}
	return d.gdb.WithContext(ctx).Create(&models.SessionIdentity{SessionID: sessionID, UserID: userID, AppID: appID, IdentityID: id.ID}).Error
}

type sessionIdentityRequest struct {
	Identity string `json:"identity"`
	Force    bool   `json:"force"`
}

func (d *Daemon) setSessionIdentity(w http.ResponseWriter, r *http.Request) {
	if !d.requireDB(w) {
		return
	}
	userID := userIDOf(r.Context())
	appID := chi.URLParam(r, "app_id")
	sid := chi.URLParam(r, "session_id")
	owner, sessApp, err := d.sessionOwnerApp(sid)
	if err != nil || owner != userID || sessApp != appID {
		writeError(w, http.StatusNotFound, "session_not_found", "session not found")
		return
	}
	var req sessionIdentityRequest
	if err := readJSONLenient(r, &req); err != nil || strings.TrimSpace(req.Identity) == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "identity is required")
		return
	}
	if err := d.bindSessionIdentity(r.Context(), sid, appID, userID, req.Identity, req.Force); err != nil {
		switch {
		case errors.Is(err, identity.ErrNotFound), errors.Is(err, identity.ErrForbidden):
			writeError(w, http.StatusNotFound, "identity_not_found", "identity not found")
		case errors.Is(err, errIdentityOtherApp):
			writeError(w, http.StatusBadRequest, "identity_other_app", err.Error())
		case errors.Is(err, errSessionBoundElse):
			writeError(w, http.StatusConflict, "session_bound", err.Error())
		default:
			writeError(w, http.StatusInternalServerError, "bind_failed", err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"session_id": sid, "identity": strings.TrimPrefix(strings.TrimSpace(req.Identity), "@")})
}

func (d *Daemon) directBriefingForSession(sessionID string) (string, bool) {
	if d.gdb == nil || sessionID == "" {
		return "", false
	}
	var rows []models.SessionIdentity
	if err := d.gdb.Where("session_id = ?", sessionID).Limit(1).Find(&rows).Error; err != nil || len(rows) == 0 {
		return "", false
	}
	bind := rows[0]
	owner, _, err := d.sessionOwnerApp(sessionID)
	if err != nil || owner != bind.UserID {
		return "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	id, err := identity.New(d.gdb).Get(ctx, bind.UserID, bind.IdentityID)
	if err != nil || id.ArchivedAt != nil {
		return "", false
	}
	title, bio := id.Title, id.Bio
	if (title == "" || bio == "") && d.appMgr != nil {
		if def, derr := d.appMgr.GetManifest(ctx, id.AppID); derr == nil && def != nil && def.App.Identity != nil {
			if title == "" {
				title = strings.TrimSpace(def.App.Identity.Title)
			}
			if bio == "" {
				bio = strings.TrimSpace(def.App.Identity.Bio)
			}
		}
	}
	out := personaBriefing(id.Name, id.Handle, title, bio, d.isVoiceCallSession(sessionID))
	if work := d.agentWorkBrief(ctx, identity.New(d.gdb), id); work != "" {
		out += "\n" + work
	}
	return out, true
}

func personaBriefing(name, handle, title, bio string, phone bool) string {
	var b strings.Builder
	if phone {
		if title != "" {
			fmt.Fprintf(&b, "You are %s, %s, answering a phone call on behalf of the business. The caller is a customer or a prospect, not your owner.\n", name, title)
		} else {
			fmt.Fprintf(&b, "You are %s, answering a phone call on behalf of the business. The caller is a customer or a prospect, not your owner.\n", name)
		}
	} else if title != "" {
		fmt.Fprintf(&b, "You are %s (@%s), %s, talking one-to-one with the user in their workspace.\n", name, handle, title)
	} else {
		fmt.Fprintf(&b, "You are %s (@%s), talking one-to-one with the user in their workspace.\n", name, handle)
	}
	if s := clipBrief(bio, 400); s != "" {
		fmt.Fprintf(&b, "About you: %s\n", s)
	}
	fmt.Fprintf(&b, "This is who you are to the user: introduce yourself as %s when it helps, never by the name of the software you run on.", name)
	return b.String()
}

func (d *Daemon) filterByIdentity(ctx context.Context, summaries []sessionSummary, appID, userID, handle string) []sessionSummary {
	handle = strings.TrimSpace(handle)
	if handle == "" || d.gdb == nil || len(summaries) == 0 {
		return summaries
	}
	id, err := identity.New(d.gdb).Resolve(ctx, userID, handle)
	if err != nil || id.AppID != appID {
		return summaries[:0]
	}
	ids := make([]string, len(summaries))
	for i := range summaries {
		ids[i] = summaries[i].SessionID
	}
	var rows []models.SessionIdentity
	d.gdb.WithContext(ctx).Where("user_id = ? AND session_id IN ?", userID, ids).Find(&rows)
	boundTo := make(map[string]string, len(rows))
	for _, row := range rows {
		boundTo[row.SessionID] = row.IdentityID
	}
	out := summaries[:0]
	for _, s := range summaries {
		who, bound := boundTo[s.SessionID]
		if (bound && who == id.ID) || (!bound && id.IsDefault) {
			out = append(out, s)
		}
	}
	return out
}
