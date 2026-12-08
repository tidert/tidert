package server

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	persistdb "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/db"

	"github.com/fluxrt/fluxrt/runtime/internal/application/policy"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

// channelAppForSession returns the channel app a member session works for, or ""
// when the session is not a channel member. Sub-agent sessions resolve through
// their root. Connectors associated to the channel app are then usable by every
// member of that channel, and only there.
func (d *Daemon) channelAppForSession(sessionID string) string {
	if d.gdb == nil || d.sessionStore == nil || sessionID == "" {
		return ""
	}
	root := sessionID
	if r, _, isSub := sessionstore.SubAgentSession(sessionID); isSub {
		root = r
	}
	var row models.ChannelMemberSession
	if persistdb.Absent(d.gdb, "channel_member_sessions", "member_session", root) {
		return ""
	}
	if err := d.gdb.Where("member_session = ?", root).Limit(1).Find(&row).Error; err != nil || row.ChannelSession == "" {
		return ""
	}
	_, app, err := d.sessionOwnerApp(row.ChannelSession)
	if err != nil {
		return ""
	}
	return app
}

func (d *Daemon) connectorScopesForSession(sessionID string) []string {
	if app := d.channelAppForSession(sessionID); app != "" {
		return []string{app}
	}
	return nil
}

// connectorAppForCall keeps the session's own app whenever it grants the tool,
// so per-app connectors behave exactly as before; only a tool granted solely to
// the member's channel is called under the channel app.
func (d *Daemon) connectorAppForCall(ctx context.Context, sessionID, appID, userID, action string) string {
	if d.hubToolCat == nil || userID == "" {
		return appID
	}
	chanApp := d.channelAppForSession(sessionID)
	if chanApp == "" || chanApp == appID {
		return appID
	}
	if hasConnectorAction(d.hubToolCat.ForUserApp(ctx, appID, userID), action) {
		return appID
	}
	if hasConnectorAction(d.hubToolCat.ForUserApp(ctx, chanApp, userID), action) {
		return chanApp
	}
	return appID
}

func hasConnectorAction(actions []policy.AvailableAction, action string) bool {
	for _, a := range actions {
		if a.Action == action {
			return true
		}
	}
	return false
}

type channelMemberView struct {
	Handle        string `json:"handle"`
	MemberApp     string `json:"member_app"`
	MemberSession string `json:"member_session"`
	Working       bool   `json:"working"`
}

// getChannelMembers lists the member sessions that run each handle of a channel
// session - the exact mapping, so clients never have to guess it from workdirs.
func (d *Daemon) getChannelMembers(w http.ResponseWriter, r *http.Request) {
	sid := sessionIDParam(r)
	if _, err := d.requireOwnedSession(r.Context(), sid); err != nil {
		writeError(w, errStatus(err), errCode(err), err.Error())
		return
	}
	out := []channelMemberView{}
	if d.gdb != nil {
		var rows []models.ChannelMemberSession
		if err := d.gdb.WithContext(r.Context()).Where("channel_session = ?", sid).Order("handle").Find(&rows).Error; err != nil {
			writeError(w, http.StatusInternalServerError, "db", err.Error())
			return
		}
		for _, row := range rows {
			v := channelMemberView{Handle: row.Handle, MemberApp: row.MemberApp, MemberSession: row.MemberSession}
			if d.sessionRunner != nil && d.sessionRunner.IsRunning(row.MemberSession) {
				var latest models.ChannelMemberSession
				v.Working = d.latestMemberRow(r.Context(), row.MemberSession, &latest) == nil && latest.ChannelSession == sid
			}
			out = append(out, v)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"members": out})
}

// channelBriefingForSession rebuilds a member session's channel briefing from the
// channel's current definition, so a role or mission edited after the member
// started still reaches it. Non-member sessions return ok=false.
func (d *Daemon) channelBriefingForSession(sessionID string) (string, bool) {
	brief, ok := d.channelBriefingBase(sessionID)
	var rules []string
	if d.chanRefsActive(sessionID) {
		rules = append(rules, chanRefsRule)
	}
	if chanChoicesOn() && isMessagingSession(sessionID) {
		if _, appID, err := d.sessionOwnerApp(sessionID); err != nil || d.appAllowsChoices(context.Background(), appID) {
			rules = append(rules, chanChoicesRule)
		}
	}
	if userID, _, err := d.sessionOwnerApp(sessionID); err == nil {
		rules = append(rules, d.customerBriefing(context.Background(), userID, sessionID)...)
	}
	if len(rules) == 0 {
		return brief, ok
	}
	if !ok {
		brief = d.sessionOwnContext(sessionID)
	}
	if brief != "" {
		brief += "\n\n"
	}
	return brief + strings.Join(rules, "\n\n"), true
}

func (d *Daemon) channelBriefingBase(sessionID string) (string, bool) {
	if d.gdb == nil || sessionID == "" {
		return "", false
	}
	var row models.ChannelMemberSession
	if persistdb.Absent(d.gdb, "channel_member_sessions", "member_session", sessionID) || d.gdb.Where("member_session = ?", sessionID).Limit(1).Find(&row).Error != nil || row.ChannelSession == "" {
		brief, ok := d.directBriefingForSession(sessionID)
		if ok {
			if own := d.sessionOwnContext(sessionID); own != "" {
				brief = own + "\n\n" + brief
			}
		}
		if quoted := d.recentQuotesContext(sessionID); quoted != "" {
			if brief != "" {
				brief += "\n\n"
			}
			return brief + quoted, true
		}
		return brief, ok
	}
	if d.appMgr == nil {
		return "", false
	}
	_, chanApp, err := d.sessionOwnerApp(row.ChannelSession)
	if err != nil {
		return "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	def, err := d.appMgr.GetManifest(ctx, chanApp)
	if err != nil || def == nil || def.Channel == nil {
		return "", false
	}
	member := channelMemberDef(def, row.Handle)
	if member == nil {
		return "", false
	}
	team := d.channelTeam(ctx, row.Principal, def)
	brief := channelBriefingWith(def, member, team)
	for _, part := range memberBriefParts {
		if text := part(d, ctx, row.Principal, chanApp, team[member.Handle].at(member.Handle), channelEntry(def.Channel) == member.Handle); text != "" {
			brief += "\n" + text
		}
	}
	if pins := channelPinsBrief(row.ChannelSession, d.channelPins(ctx, row.Principal, row.ChannelSession)); pins != "" {
		brief += "\n\n" + pins
	}
	return brief, true
}

func (d *Daemon) isChannelMemberSession(sessionID string) bool {
	if d.gdb == nil || sessionID == "" {
		return false
	}
	var n int64
	d.gdb.Model(&models.ChannelMemberSession{}).Where("member_session = ?", sessionID).Count(&n)
	return n > 0
}

func (d *Daemon) channelMemberFor(ctx context.Context, channelSession, handle string) *schema.ChannelMember {
	if d.appMgr == nil {
		return nil
	}
	_, chanApp, err := d.sessionOwnerApp(channelSession)
	if err != nil {
		return nil
	}
	def, err := d.appMgr.GetManifest(ctx, chanApp)
	if err != nil || def == nil {
		return nil
	}
	return channelMemberDef(def, handle)
}

// applyChannelMemberModel pins the channel-defined model on the member session
// the same way the session model picker does (a model_changed event with the
// model's window), only when it changed since the channel last applied one, so
// a model chosen outside the channel is never overwritten.
func (d *Daemon) applyChannelMemberModel(ctx context.Context, channelSession, handle, sid, memberApp, owner, jwt, model string) {
	if d.gdb == nil || d.sessionStore == nil {
		return
	}
	model = strings.TrimSpace(model)
	var row models.ChannelMemberSession
	if err := d.gdb.WithContext(ctx).First(&row, "channel_session = ? AND handle = ?", channelSession, handle).Error; err != nil {
		return
	}
	if row.AppliedModel == model {
		return
	}
	st, err := d.sessionStore.State(sid)
	if err != nil || st == nil {
		return
	}
	st.RLock()
	entry := st.EntryAgent
	st.RUnlock()
	def, err := d.appMgr.GetManifest(ctx, memberApp)
	if err != nil || def == nil {
		return
	}
	agentID, _ := resolveEntryAgent(def, entry)
	if agentID == "" {
		return
	}
	ctxApp, cancel := appendCtx(ctx)
	defer cancel()
	meta := &sessionstore.MetaPayload{Model: model, AgentID: agentID}
	if model != "" {
		meta.MaxContextTokens = d.resolveModelWindow(ctxApp, jwt, model, 0)
		meta.MaxOutputTokens = d.resolveModelMaxOutput(ctxApp, jwt, model)
	}
	if _, err := d.sessionStore.AppendDurable(ctxApp, sessionstore.Event{
		Type: sessionstore.EventModelChanged, SessionID: sid, AppID: memberApp, UserID: owner, Meta: meta,
	}); err != nil {
		if d.logger != nil {
			d.logger.Warn("channel: apply member model failed", "sid", sid, "err", err.Error())
		}
		return
	}
	d.gdb.WithContext(ctx).Model(&models.ChannelMemberSession{}).
		Where("channel_session = ? AND handle = ?", channelSession, handle).
		Update("applied_model", model)
}

func (d *Daemon) sessionOwnContext(sessionID string) string {
	if d.sessionStore == nil {
		return ""
	}
	st, err := d.sessionStore.State(sessionID)
	if err != nil || st == nil {
		return ""
	}
	st.RLock()
	defer st.RUnlock()
	return strings.TrimSpace(st.ContextExtra)
}
