package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/identity"
	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
)

const shopFAQMax = 4000

// appendOwnerFAQ adds one line to what the owner already answered (owner_faq), which the agent reads for every
// customer; the oldest lines go first once it is full.
func (d *Daemon) appendOwnerFAQ(ctx context.Context, store *identity.Store, userID, line string) bool {
	if store == nil {
		return false
	}
	scope := identity.UserScope(userID)
	current, err := store.CompanyAnswers(ctx, userID, scope)
	if err != nil {
		return false
	}
	faq := strings.TrimSpace(d.companyAnswer(ctx, userID, "owner_faq"))
	if strings.Contains(foldSearch(faq), foldSearch(strings.TrimPrefix(line, "- "))) {
		return true
	}
	faq = strings.TrimSpace(faq + "\n" + line)
	for len([]rune(faq)) > shopFAQMax {
		if i := strings.Index(faq, "\n"); i > 0 {
			faq = faq[i+1:]
		} else {
			faq = string([]rune(faq)[len([]rune(faq))-shopFAQMax:])
		}
	}
	merged, err := mergeSheet(current, map[string]*sheetAnswer{"owner_faq": {Label: "Answers the owner already gave (use them for every customer, without asking the owner again)", Value: faq}})
	return err == nil && store.SetCompanyAnswers(ctx, userID, scope, merged) == nil
}

// POST /api/owner/alerts/{id}/answer {text, save}
func (d *Daemon) answerOwnerAlert(w http.ResponseWriter, r *http.Request) {
	userID, store, ok := d.identityCaller(w, r)
	if !ok {
		return
	}
	var req struct {
		Text string `json:"text"`
		Save bool   `json:"save"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	text := strings.TrimSpace(req.Text)
	if text == "" || len([]rune(text)) > ownerTextMax {
		writeError(w, http.StatusBadRequest, "bad_text", "write the answer, 2000 characters at most")
		return
	}
	answered, saved, err := d.answerAlertAs(r.Context(), store, userID, chi.URLParam(r, "id"), text, req.Save, d.resolveGatewayJWT(r))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "no such alert")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"answered": answered, "saved": saved})
}

func (d *Daemon) answerAlertAs(ctx context.Context, store *identity.Store, userID, alertID, text string, save bool, bearer string) (bool, bool, error) {
	var a models.OwnerAlert
	if d.gdb.WithContext(ctx).Where("id = ? AND user_id = ?", alertID, userID).Limit(1).Find(&a).Error != nil || a.ID == "" {
		return false, false, errors.New("no such alert")
	}
	var params map[string]string
	_ = json.Unmarshal([]byte(a.Params), &params)
	question := firstNonEmpty(params["message"], params["problems"])
	answered := false
	if a.SessionID != "" {
		if seq, appID, err := d.appendThreadNote(ctx, userID, a.SessionID, ownerNotePrefix+text); err == nil {
			answered = true
			paused := d.threadPaused(ctx, a.SessionID)
			if !paused && d.sessionRunner != nil && d.sessionRunner.IsRunning(a.SessionID) {
				lateArrival(a.SessionID)
			}
			if !paused && d.sessionRunner != nil && !d.sessionRunner.IsRunning(a.SessionID) {
				d.runTurnAsyncMsg(a.SessionID, appID, userID, d.wakeJWT(ctx, userID, bearer), "", "", "", "", "", seq)
			}
		}
	}
	saved := false
	if save {
		line := "- " + cut(strings.ReplaceAll(question, "\n", " "), 300) + " → " + strings.ReplaceAll(text, "\n", " ")
		if question == "" {
			line = "- " + strings.ReplaceAll(text, "\n", " ")
		}
		saved = d.appendOwnerFAQ(ctx, store, userID, line)
	}
	now := time.Now().UTC()
	d.gdb.WithContext(ctx).Model(&models.OwnerAlert{}).Where("id = ? AND user_id = ? AND done_at IS NULL", a.ID, userID).Update("done_at", &now)
	return answered, saved, nil
}
