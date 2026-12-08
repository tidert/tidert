package server

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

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
