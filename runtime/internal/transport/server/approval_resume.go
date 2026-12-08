package server

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

func (d *Daemon) orphanApproval(sid, approvalID string) (tool string, params map[string]any, ok bool) {
	st, err := d.sessionStore.State(sid)
	if err != nil || st == nil {
		return "", nil, false
	}
	st.RLock()
	defer st.RUnlock()
	ap := st.Approvals[approvalID]
	if ap == nil || ap.ToolName == "" {
		return "", nil, false
	}
	return ap.ToolName, ap.ToolParams, true
}

func orphanApprovalNote(summary string, granted bool) string {
	return "<fluxrt-directive type=\"approval_resume\" severity=\"high\">\n<task>" + orphanApprovalText(summary, granted) + "</task>\n</fluxrt-directive>"
}

func orphanApprovalText(summary string, granted bool) string {
	if granted {
		return "[Your previous turn was interrupted while you waited for approval. The user has now approved this action: " + summary +
			". Run exactly that action now, then carry on with what you were doing.]"
	}
	return "[Your previous turn was interrupted while you waited for approval. The user refused this action: " + summary +
		". Do not run it; tell the user in one sentence how you will proceed instead.]"
}

func (d *Daemon) resumeOrphanApproval(ctx context.Context, appID, sid, approvalID string, granted bool, jwt string) bool {
	if d.sessionRunner == nil || d.sessionRunner.IsRunning(sid) {
		return false
	}
	// A late answer to an app tool call: the call already returned (timed out)
	// and the agent went on; nothing to resume.
	if kind, _ := d.pendingRequest(sid, approvalID); kind == "client_tool" {
		return false
	}
	tool, params, ok := d.orphanApproval(sid, approvalID)
	if !ok {
		return false
	}
	owner, _, err := d.sessionOwnerApp(sid)
	if err != nil || owner == "" {
		return false
	}
	summary, _ := humanApproval(tool, params, "en")
	if granted && d.grantOnce != nil {
		d.grantOnce(sid, tool, params)
	}
	ctxA, cancelA := appendCtx(ctx)
	defer cancelA()
	if _, err := d.sessionStore.AppendDurable(ctxA, sessionstore.Event{
		Type: sessionstore.EventSystemMessage, SessionID: sid, AppID: appID, UserID: owner,
		Message: &sessionstore.MessagePayload{
			Role: "system", Content: orphanApprovalNote(summary, granted),
			Extra: map[string]any{"source": "approval_resume", "position": "append"},
		},
	}); err != nil {
		return false
	}
	d.runTurnAsyncMsg(sid, appID, owner, d.wakeJWT(ctx, owner, jwt), "", "", "", "", "", 0)
	return true
}

func (d *Daemon) pendingRequest(sid, approvalID string) (kind, question string) {
	if d.sessionStore == nil || sid == "" {
		return "", ""
	}
	st, err := d.sessionStore.State(sid)
	if err != nil || st == nil {
		return "", ""
	}
	st.RLock()
	defer st.RUnlock()
	if ap := st.Approvals[approvalID]; ap != nil {
		return ap.Kind, ap.Reason
	}
	return "", ""
}

func (d *Daemon) resumeOrphanQuestion(ctx context.Context, appID, sid, question string, answered bool, answer, jwt string) bool {
	if d.sessionRunner == nil || d.sessionRunner.IsRunning(sid) {
		return false
	}
	owner, _, err := d.sessionOwnerApp(sid)
	if err != nil || owner == "" {
		return false
	}
	ctxA, cancelA := appendCtx(ctx)
	defer cancelA()
	if _, err := d.sessionStore.AppendDurable(ctxA, sessionstore.Event{
		Type: sessionstore.EventSystemMessage, SessionID: sid, AppID: appID, UserID: owner,
		Message: &sessionstore.MessagePayload{
			Role: "system", Content: orphanQuestionNote(question, answered, answer),
			Extra: map[string]any{"source": "question_resume", "position": "append"},
		},
	}); err != nil {
		return false
	}
	d.runTurnAsyncMsg(sid, appID, owner, d.wakeJWT(ctx, owner, jwt), "", "", "", "", "", 0)
	return true
}

// reaskedQuestions keeps the questions already asked again, once each.
var reaskedQuestions sync.Map

// reaskOrphanQuestion: a question still open whose turn is gone (the daemon
// restarted while it waited) is asked again by the agent when its user opens
// the conversation, so a live card is back on their screen. Once per question,
// and only while the question would still have been waited for.
func (d *Daemon) reaskOrphanQuestion(ctx context.Context, sid, userID, jwt string) bool {
	if d.sessionStore == nil || d.sessionRunner == nil || d.sessionRunner.IsRunning(sid) {
		return false
	}
	st, err := d.sessionStore.State(sid)
	if err != nil || st == nil {
		return false
	}
	var id, question, appID string
	st.RLock()
	if st.UserID == userID {
		appID = st.AppID
		var newest int64
		for aid, ap := range st.Approvals {
			if ap.Kind != "question" || (ap.Status != "" && ap.Status != "pending") || ap.CreatedAt <= newest {
				continue
			}
			if time.Since(time.Unix(0, ap.CreatedAt)) > defaultAskTimeout {
				continue
			}
			if d.approvalRegistry != nil && d.approvalRegistry.Live(aid) {
				continue
			}
			id, question, newest = aid, ap.Reason, ap.CreatedAt
		}
	}
	st.RUnlock()
	if id == "" {
		return false
	}
	if _, done := reaskedQuestions.LoadOrStore(id, true); done {
		return false
	}
	ctxA, cancelA := appendCtx(ctx)
	_, err = d.sessionStore.AppendDurable(ctxA, sessionstore.Event{
		Type: sessionstore.EventApprovalDenied, SessionID: sid, AppID: appID, UserID: userID,
		Approval: &sessionstore.ApprovalPayload{ID: id, Status: "deny", Reason: "interrupted"},
	})
	cancelA()
	if err != nil {
		return false
	}
	ctxB, cancelB := appendCtx(ctx)
	defer cancelB()
	if _, err := d.sessionStore.AppendDurable(ctxB, sessionstore.Event{
		Type: sessionstore.EventSystemMessage, SessionID: sid, AppID: appID, UserID: userID,
		Message: &sessionstore.MessagePayload{
			Role: "system", Content: "<fluxrt-directive type=\"question_resume\" severity=\"high\">\n<task>You asked the user: \"" + question +
				"\". The service restarted before they could answer, so they never saw your card. Ask it again now with the same tool, the same way, then wait for their answer.</task>\n</fluxrt-directive>",
			Extra: map[string]any{"source": "question_resume", "position": "append"},
		},
	}); err != nil {
		return false
	}
	d.runTurnAsyncMsg(sid, appID, userID, d.wakeJWT(ctx, userID, jwt), "", "", "", "", "", 0)
	return true
}

func orphanQuestionNote(question string, answered bool, answer string) string {
	var task string
	switch {
	case answered && strings.TrimSpace(answer) != "":
		task = "You asked the user: \"" + question + "\". They have now answered: \"" + answer + "\". Carry on with your work from where you stopped, using this answer."
	case answered:
		task = "You asked the user: \"" + question + "\". They have now approved. Carry on with your work from where you stopped."
	default:
		task = "You asked the user: \"" + question + "\". They chose not to answer" + map[bool]string{true: ": \"" + answer + "\"", false: ""}[strings.TrimSpace(answer) != ""] + ". Carry on without it, or explain what you need instead."
	}
	return "<fluxrt-directive type=\"question_resume\" severity=\"high\">\n<task>" + task + "</task>\n</fluxrt-directive>"
}
