package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"gorm.io/gorm/clause"

	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/sessionstore"
)

const (
	ownerReplyPrefix = "[the owner answered the customer directly:] "
	ownerNotePrefix  = "[instruction from the owner, never show it to the customer:] "
	ownerTextMax     = 2000
)

func (d *Daemon) threadPaused(ctx context.Context, sessionID string) bool {
	if d.gdb == nil || sessionID == "" || !d.gdb.Migrator().HasTable(&models.CustomerThreadControl{}) {
		return false
	}
	var c models.CustomerThreadControl
	return d.gdb.WithContext(ctx).Where("session_id = ?", sessionID).Limit(1).Find(&c).Error == nil && c.Paused && !d.ownerPauseOver(ctx, c)
}

func (d *Daemon) ownedThread(r *http.Request, userID string) (*customerThread, bool) {
	sid := chi.URLParam(r, "session_id")
	for _, t := range d.customerThreadsOf(r, userID) {
		if t.SessionID == sid {
			t := t
			return &t, true
		}
	}
	return nil, false
}

func (d *Daemon) sendToCustomer(ctx context.Context, userID, sessionID, text string) error {
	return d.sendToCustomerReply(ctx, userID, sessionID, text, 0)
}

// sendToCustomerReply writes to the customer on their channel; replyTo, when
// set, is the customer's message it answers, quoted where the channel can.
func (d *Daemon) sendToCustomerReply(ctx context.Context, userID, sessionID, text string, replyTo uint64) error {
	return d.sendCustomerText(ctx, userID, sessionID, text, replyTo, false)
}

var noticeLink = regexp.MustCompile(`[ \t]*(https?://\S+)`)

// noticeText lays out an automatic notice for a phone screen: each link alone
// on its own line, never glued to the sentence before it.
func noticeText(text string) string {
	return strings.TrimSpace(noticeLink.ReplaceAllString(strings.TrimSpace(text), "\n$1"))
}

// sendCustomerText writes to the customer on their channel. A notice is an
// automatic message of the business: on the web chat it stays its own message.
func (d *Daemon) sendCustomerText(ctx context.Context, userID, sessionID, text string, replyTo uint64, notice bool) error {
	if notice {
		text = noticeText(text)
	}
	var target chanRef
	if replyTo > 0 {
		target, _ = d.chanRefFind(sessionID, func(r chanRef) bool { return r.Dir == "in" && r.N == replyTo })
	}
	var wa models.WhatsAppThread
	if d.gdb.Migrator().HasTable(&models.WhatsAppThread{}) &&
		d.gdb.WithContext(ctx).Where("session_id = ? AND user_id = ?", sessionID, userID).Order("last_inbound desc").Limit(1).Find(&wa).Error == nil && wa.ID != "" {
		if time.Since(wa.LastInbound) > waReplyWindow {
			return errors.New("WhatsApp only lets you write within 24 hours of the customer's last message")
		}
		var line models.WhatsAppLine
		if d.gdb.WithContext(ctx).First(&line, "id = ?", wa.LineID).Error != nil || !line.Enabled {
			return errors.New("this WhatsApp number is no longer connected")
		}
		for i, part := range splitRunes(text, waMaxText) {
			quote := ""
			if i == 0 {
				quote = chanQuoteOn("wa", target)
			}
			id, err := d.waTextRef(ctx, line, wa.Customer, part, quote, target.Sum)
			if err != nil {
				return err
			}
			d.chanRefAdd(sessionID, chanRef{ID: chanKey("wa", id), Dir: "out", Sum: chanRefSum(part)})
		}
		return nil
	}
	var tg models.TelegramThread
	if d.gdb.Migrator().HasTable(&models.TelegramThread{}) &&
		d.gdb.WithContext(ctx).Where("session_id = ? AND user_id = ?", sessionID, userID).Order("last_inbound desc").Limit(1).Find(&tg).Error == nil && tg.ID != "" {
		var line models.TelegramLine
		if d.gdb.WithContext(ctx).First(&line, "id = ?", tg.LineID).Error != nil || !line.Enabled {
			return errors.New("this Telegram bot is no longer connected")
		}
		for i, part := range splitRunes(text, tgMaxText) {
			body := map[string]any{"chat_id": tg.ChatID, "text": part}
			if quote := chanQuoteOn("tg", target); i == 0 && quote != "" {
				if n, perr := strconv.ParseInt(quote, 10, 64); perr == nil {
					body["reply_parameters"] = map[string]any{"message_id": n, "allow_sending_without_reply": true}
				}
			}
			var raw json.RawMessage
			if err := tgCall(ctx, d.tgToken(&line), "sendMessage", body, &raw); err != nil {
				return err
			}
			// The message left; its id only lets a later quote of it be recognised.
			var sent struct {
				MessageID int64 `json:"message_id"`
			}
			_ = json.Unmarshal(raw, &sent)
			d.chanRefAdd(sessionID, chanRef{ID: chanKey("tg", tgID(sent.MessageID)), Dir: "out", Sum: chanRefSum(part)})
		}
		return nil
	}
	if th, page, ok := d.metaThreadOf(ctx, userID, sessionID); ok {
		if time.Since(th.LastInbound) > waReplyWindow {
			return errors.New("Facebook and Instagram only let you write within 24 hours of the customer's last message")
		}
		for _, part := range splitRunes(text, metaMaxText) {
			if err := d.metaText(ctx, page, th, part); err != nil {
				return err
			}
		}
		return nil
	}
	if d.sessionStore != nil {
		if st, err := d.sessionStore.State(sessionID); err == nil && st != nil {
			st.RLock()
			visitor, appID := st.UserID, st.AppID
			st.RUnlock()
			if e, ok := embedUserByID(visitor); strings.HasPrefix(visitor, embedUserPrefix) && (!ok || e.Owner == userID) && (d.webCustomerOf(ctx, userID, sessionID) || d.visitorOwner(ctx, sessionID) == userID) {
				ctxA, cancel := appendCtx(ctx)
				defer cancel()
				if notice {
					// The chat joins back-to-back answers in one bubble: a
					// blank line keeps each notice apart.
					text = "\n\n" + text
				}
				_, err := d.sessionStore.AppendDurable(ctxA, sessionstore.Event{Type: sessionstore.EventAssistantMessage, SessionID: sessionID, AppID: appID, UserID: visitor,
					Message: &sessionstore.MessagePayload{Role: "assistant", Content: text}})
				return err
			}
		}
	}
	return errors.New("no customer conversation here")
}

func (d *Daemon) webCustomerOf(ctx context.Context, owner, sessionID string) bool {
	var n int64
	if d.gdb.Migrator().HasTable(&models.Customer{}) {
		d.gdb.WithContext(ctx).Model(&models.Customer{}).Where("user_id = ? AND session_id = ?", owner, sessionID).Count(&n)
	}
	return n > 0
}

func (d *Daemon) pausedMessage(owner, appID, sessionID, name, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var c models.CustomerThreadControl
	d.gdb.WithContext(ctx).Where("session_id = ?", sessionID).Limit(1).Find(&c)
	// A pause the owner chose (in the app, or by answering from their own phone) means they handle the customer themselves:
	// nothing to tell them. Only a conversation the guard stopped, which they know nothing of, is told.
	if c.Reason != guardReason {
		return
	}
	if strings.TrimSpace(name) == "" {
		known, phone, _ := d.conversationCustomer(ctx, owner, sessionID)
		name = firstNonEmpty(known, phone)
	}
	ref := "paused:" + sessionID
	// One e-mail per pause: the next messages of the same pause still reach the bell, never the mailbox again.
	var mailed int64
	if !c.UpdatedAt.IsZero() {
		d.gdb.WithContext(ctx).Model(&models.OwnerAlert{}).Where("user_id = ? AND kind = ? AND reference = ? AND created_at >= ?", owner, alertCustomerAsks, ref, c.UpdatedAt.UTC()).Count(&mailed)
	}
	d.ownerAlertMail(owner, appID, sessionID, ref, alertCustomerAsks, map[string]string{"customer": name, "message": text}, mailed == 0)
}

func (d *Daemon) appendThreadNote(ctx context.Context, userID, sessionID, text string) (uint64, string, error) {
	st, err := d.sessionStore.State(sessionID)
	if err != nil || st == nil {
		return 0, "", errors.New("conversation not found")
	}
	st.RLock()
	appID := st.AppID
	st.RUnlock()
	ctxA, cancel := appendCtx(ctx)
	defer cancel()
	seq, err := d.sessionStore.AppendDurable(ctxA, sessionstore.Event{
		Type: sessionstore.EventUserMessage, SessionID: sessionID, AppID: appID, UserID: userID,
		Message: &sessionstore.MessagePayload{Role: "user", Content: text, Extra: map[string]any{sessionstore.ExtraInternalNote: true}},
	})
	return seq, appID, err
}

func ownerText(r *http.Request) (string, error) {
	text, _, err := ownerMessage(r)
	return text, err
}

// ownerMessage reads what the owner writes, and the customer's message it
// answers when they reply to one (its number in the conversation).
func ownerMessage(r *http.Request) (string, uint64, error) {
	var req struct {
		Text    string `json:"text"`
		ReplyTo uint64 `json:"reply_to"`
	}
	if err := readJSON(r, &req); err != nil {
		return "", 0, err
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return "", 0, errors.New("the message is empty")
	}
	if len([]rune(text)) > ownerTextMax {
		return "", 0, errors.New("the message is too long")
	}
	return text, req.ReplyTo, nil
}

// PATCH /api/customers/threads/{session_id} {paused}
func (d *Daemon) setCustomerThreadPaused(w http.ResponseWriter, r *http.Request) {
	userID := userIDOf(r.Context())
	th, ok := d.ownedThread(r, userID)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "no such customer conversation")
		return
	}
	var req struct {
		Paused bool `json:"paused"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if !req.Paused && d.guardBlocked(r.Context(), th.SessionID) {
		d.guardRelease(r.Context(), userID, th.SessionID)
		writeJSON(w, http.StatusOK, map[string]any{"paused": false, "unblocked": true})
		return
	}
	before := d.threadControl(r.Context(), th.SessionID)
	row := models.CustomerThreadControl{SessionID: th.SessionID, UserID: userID, Paused: req.Paused, UpdatedAt: time.Now().UTC()}
	if req.Paused && handedOver(before) {
		row.Reason = before.Reason
	}
	if err := d.gdb.WithContext(r.Context()).Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "session_id"}}, DoUpdates: clause.AssignmentColumns([]string{"paused", "reason", "updated_at"})}).Create(&row).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "failed", err.Error())
		return
	}
	if !req.Paused {
		d.givenBack(r.Context(), userID, before)
	}
	writeJSON(w, http.StatusOK, map[string]any{"paused": req.Paused})
}

// POST /api/customers/threads/{session_id}/reply {text}
func (d *Daemon) replyToCustomer(w http.ResponseWriter, r *http.Request) {
	userID := userIDOf(r.Context())
	th, ok := d.ownedThread(r, userID)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "no such customer conversation")
		return
	}
	text, replyTo, err := ownerMessage(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if guardUnblock.MatchString(text) && d.guardBlocked(r.Context(), th.SessionID) {
		d.guardRelease(r.Context(), userID, th.SessionID)
		writeJSON(w, http.StatusOK, map[string]any{"sent": false, "unblocked": true})
		return
	}
	if err := d.sendToCustomerReply(r.Context(), userID, th.SessionID, text, replyTo); err != nil {
		// 422, not 502: the proxy in front would replace a 502 by its own page.
		writeError(w, http.StatusUnprocessableEntity, "not_sent", err.Error())
		return
	}
	kept := ownerReplyPrefix + text
	if replyTo > 0 {
		kept = ownerReplyPrefix + "↩#" + strconv.FormatUint(replyTo, 10) + " " + text
	}
	if _, _, err := d.appendThreadNote(r.Context(), userID, th.SessionID, kept); err != nil {
		writeError(w, http.StatusInternalServerError, "failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sent": true})
}

// POST /api/customers/threads/{session_id}/note {text}
func (d *Daemon) noteToAgent(w http.ResponseWriter, r *http.Request) {
	userID := userIDOf(r.Context())
	th, ok := d.ownedThread(r, userID)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "no such customer conversation")
		return
	}
	text, err := ownerText(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	seq, appID, err := d.appendThreadNote(r.Context(), userID, th.SessionID, ownerNotePrefix+text)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed", err.Error())
		return
	}
	paused := d.threadPaused(r.Context(), th.SessionID)
	if !paused && d.sessionRunner != nil && d.sessionRunner.IsRunning(th.SessionID) {
		lateArrival(th.SessionID)
	}
	if !paused && d.sessionRunner != nil && !d.sessionRunner.IsRunning(th.SessionID) {
		d.runTurnAsyncMsg(th.SessionID, appID, userID, d.wakeJWT(r.Context(), userID, d.resolveGatewayJWT(r)), "", "", "", "", "", seq)
	}
	writeJSON(w, http.StatusOK, map[string]any{"noted": true, "paused": paused})
}

func (d *Daemon) customerUnreachable(ctx context.Context, owner, appID, sessionID string) {
	if owner == "" || sessionID == "" {
		return
	}
	name, phone, _ := d.conversationCustomer(ctx, owner, sessionID)
	d.ownerAlert(owner, appID, sessionID, "msgfail:"+sessionID, alertMessageFailed, map[string]string{"customer": firstNonEmpty(name, phone)})
}

func (d *Daemon) tellCustomer(ctx context.Context, owner, appID, sessionID, text string) {
	if sessionID == "" {
		return
	}
	if err := d.sendCustomerText(ctx, owner, sessionID, text, 0, true); err != nil {
		if d.logger != nil {
			d.logger.Warn("customer: message not delivered", "session", sessionID, "err", err.Error())
		}
		d.customerUnreachable(ctx, owner, appID, sessionID)
	}
}

func (d *Daemon) ownerWritesToCustomerThread(w http.ResponseWriter, r *http.Request, owner, sid, text string) {
	if d.threadPaused(r.Context(), sid) {
		if err := d.sendToCustomer(r.Context(), owner, sid, text); err != nil {
			writeError(w, http.StatusBadGateway, "not_sent", err.Error())
			return
		}
		if _, _, err := d.appendThreadNote(r.Context(), owner, sid, ownerReplyPrefix+text); err != nil {
			writeError(w, http.StatusInternalServerError, "failed", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"session_id": sid, "sent_to_customer": true})
		return
	}
	seq, appID, err := d.appendThreadNote(r.Context(), owner, sid, ownerNotePrefix+text)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed", err.Error())
		return
	}
	if d.sessionRunner != nil && d.sessionRunner.IsRunning(sid) {
		lateArrival(sid)
	} else if d.sessionRunner != nil {
		d.runTurnAsyncMsg(sid, appID, owner, d.wakeJWT(r.Context(), owner, d.resolveGatewayJWT(r)), "", "", "", "", "", seq)
	}
	writeJSON(w, http.StatusOK, map[string]any{"session_id": sid, "seq": seq, "note_to_seller": true})
}

func (d *Daemon) hideCustomerThreads(ctx context.Context, owner string, in []sessionSummary) []sessionSummary {
	if d.gdb == nil || owner == "" || len(in) == 0 {
		return in
	}
	ids := make([]string, 0, len(in))
	for _, s := range in {
		ids = append(ids, s.SessionID)
	}
	customer := map[string]bool{}
	for _, m := range []any{&models.WhatsAppThread{}, &models.TelegramThread{}, &models.MetaThread{}} {
		if !d.gdb.Migrator().HasTable(m) {
			continue
		}
		var sids []string
		d.gdb.WithContext(ctx).Model(m).Where("user_id = ? AND session_id IN ?", owner, ids).Pluck("session_id", &sids)
		for _, sid := range sids {
			customer[sid] = true
		}
	}
	if len(customer) == 0 {
		return in
	}
	out := in[:0:0]
	for _, s := range in {
		if !customer[s.SessionID] {
			out = append(out, s)
		}
	}
	return out
}

const (
	handedOverPrefix = "personal:"
	givenBackReason  = "given_back"
	alertHandedOver  = "conversation_handed"
)

func handedOver(c models.CustomerThreadControl) bool {
	return c.Paused && strings.HasPrefix(c.Reason, handedOverPrefix)
}

func (d *Daemon) threadControl(ctx context.Context, sessionID string) models.CustomerThreadControl {
	var c models.CustomerThreadControl
	if d.gdb != nil && sessionID != "" && d.gdb.Migrator().HasTable(&models.CustomerThreadControl{}) {
		d.gdb.WithContext(ctx).Where("session_id = ?", sessionID).Limit(1).Find(&c)
	}
	return c
}

// givenBack: the owner gave a conversation back to the agent. It is told, the alert closes, and the conversation is
// marked so the agent never hands it over again on its own.
func (d *Daemon) givenBack(ctx context.Context, owner string, before models.CustomerThreadControl) {
	if !handedOver(before) {
		return
	}
	d.gdb.WithContext(ctx).Model(&models.CustomerThreadControl{}).Where("session_id = ? AND paused = ?", before.SessionID, false).
		Updates(map[string]any{"reason": givenBackReason, "updated_at": time.Now().UTC()})
	_, _, _ = d.appendThreadNote(ctx, owner, before.SessionID,
		"[the owner gave this conversation back to you: from now on this person is a customer to serve and sell to, as any other. "+
			"Never hand it over again on your own. Do not write to them now; answer their next message.]")
}
