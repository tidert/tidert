package server

import (
	"context"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/application/policy/approval"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

// answerPendingQuestion answers, with what the user just wrote, the question
// the running turn waits on. It reports false when no live question waits.
// closeOrphanQuestions answers, with the user's new message, the cards still
// open whose turn is gone (the daemon restarted while they waited): that
// message is the answer and starts the next turn itself, so a stale card is
// never left on the screen above the agent's real question.
func (d *Daemon) closeOrphanQuestions(ctx context.Context, appID, sid, uid, text string) int {
	if d.sessionStore == nil {
		return 0
	}
	st, err := d.sessionStore.State(sid)
	if err != nil || st == nil {
		return 0
	}
	var ids []string
	st.RLock()
	for aid, ap := range st.Approvals {
		if ap.Kind != "question" || (ap.Status != "" && ap.Status != "pending") {
			continue
		}
		if d.approvalRegistry != nil && d.approvalRegistry.Live(aid) {
			continue
		}
		ids = append(ids, aid)
	}
	st.RUnlock()
	answer := strings.TrimSpace(text)
	if answer == "" {
		answer = "(the user sent files, in the next message)"
	}
	closed := 0
	for _, id := range ids {
		if _, err := d.sessionStore.Append(ctx, sessionstore.Event{
			Type: sessionstore.EventApprovalGranted, SessionID: sid, AppID: appID, UserID: uid,
			Approval: &sessionstore.ApprovalPayload{ID: id, Status: "approve", Reason: answer},
		}); err == nil {
			closed++
		}
	}
	return closed
}

func (d *Daemon) answerPendingQuestion(ctx context.Context, appID, sid, uid, text string) bool {
	if d.sessionStore == nil || d.approvalRegistry == nil {
		return false
	}
	st, err := d.sessionStore.State(sid)
	if err != nil || st == nil {
		return false
	}
	id := ""
	var at int64
	st.RLock()
	for aid, ap := range st.Approvals {
		if ap.Kind != "question" || (ap.Status != "" && ap.Status != "pending") || !d.approvalRegistry.Live(aid) {
			continue
		}
		if c := ap.CreatedAt; id == "" || c > at {
			id, at = aid, c
		}
	}
	st.RUnlock()
	if id == "" {
		return false
	}
	answer := strings.TrimSpace(text)
	if answer == "" {
		answer = "(the owner sent photos, in the message below)"
	}
	if _, err := d.sessionStore.Append(ctx, sessionstore.Event{
		Type:      sessionstore.EventApprovalGranted,
		SessionID: sid,
		AppID:     appID,
		UserID:    uid,
		Approval:  &sessionstore.ApprovalPayload{ID: id, Status: "approve", Reason: answer},
	}); err != nil {
		return false
	}
	return d.approvalRegistry.Resolve(id, approval.Resolution{Result: approval.ResultApproved, Reason: answer})
}
