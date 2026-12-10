package server

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	persistdb "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/db"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/safego"
)

const (
	tgSecretApp   = "__telegram__"
	tgTokenPrefix = "bot_token:"
	tgMaxText     = 4000
)

func (d *Daemon) tgToken(line *models.TelegramLine) string {
	tok, _ := d.ensureSecretStore().get(line.UserID, tgSecretApp, tgTokenPrefix+line.ID)
	return tok
}

func tgCall(ctx context.Context, token, method string, body any, out any) error {
	raw, _ := json.Marshal(body)
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, telegramAPIBase+"/bot"+url.PathEscape(token)+"/"+method, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("could not reach Telegram: %w", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var env struct {
		OK          bool            `json:"ok"`
		Description string          `json:"description"`
		Result      json.RawMessage `json:"result"`
	}
	if json.Unmarshal(data, &env) != nil {
		return fmt.Errorf("Telegram answered HTTP %d", resp.StatusCode)
	}
	if !env.OK {
		return errors.New("Telegram refused: " + firstNonEmpty(env.Description, fmt.Sprintf("HTTP %d", resp.StatusCode)))
	}
	if out != nil && len(env.Result) > 0 {
		return json.Unmarshal(env.Result, out)
	}
	return nil
}

func (d *Daemon) telegramLineView(l *models.TelegramLine) map[string]any {
	return map[string]any{"id": l.ID, "app_id": l.AppID, "identity": l.Identity, "username": l.Username, "name": l.Name,
		"enabled": l.Enabled, "link": "https://t.me/" + l.Username}
}

// POST /api/telegram/lines
func (d *Daemon) createTelegramLine(w http.ResponseWriter, r *http.Request) {
	userID := userIDOf(r.Context())
	if userID == "" || userID == "anonymous" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in required")
		return
	}
	var req struct {
		AppID    string `json:"app_id"`
		Identity string `json:"identity"`
		BotToken string `json:"bot_token"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	req.BotToken = strings.TrimSpace(req.BotToken)
	if req.BotToken == "" {
		writeError(w, http.StatusBadRequest, "missing", "bot_token is required")
		return
	}
	appID := strings.TrimSpace(req.AppID)
	handle := strings.TrimPrefix(strings.TrimSpace(req.Identity), "@")
	if handle != "" {
		h, app, ok := d.resolveAgentHandle(r.Context(), userID, handle)
		if !ok {
			writeError(w, http.StatusBadRequest, "unknown_agent", "no agent @"+handle)
			return
		}
		handle, appID = h, app
	}
	if appID == "" {
		appID = "fluxrt-support"
	}
	var me struct {
		ID        int64  `json:"id"`
		FirstName string `json:"first_name"`
		Username  string `json:"username"`
	}
	if err := tgCall(r.Context(), req.BotToken, "getMe", map[string]any{}, &me); err != nil {
		writeError(w, http.StatusBadRequest, "telegram_refused", err.Error())
		return
	}
	botID := strconv.FormatInt(me.ID, 10)
	var line models.TelegramLine
	if d.gdb.WithContext(r.Context()).Where("user_id = ? AND bot_id = ?", userID, botID).Limit(1).Find(&line).Error == nil && line.ID != "" {
		line.AppID, line.Identity, line.Username, line.Name, line.Enabled = appID, handle, me.Username, me.FirstName, true
	} else {
		secret, err := randomSecret()
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed", err.Error())
			return
		}
		line = models.TelegramLine{ID: uuid.NewString(), UserID: userID, AppID: appID, Identity: handle, BotID: botID, Username: me.Username,
			Name: me.FirstName, SecretToken: secret, Enabled: true, CreatedAt: time.Now().UTC()}
	}
	hook := map[string]any{"url": d.publicAPIBase() + "/api/public/telegram/" + line.ID, "secret_token": line.SecretToken,
		"allowed_updates": []string{"message"}, "drop_pending_updates": true}
	if err := tgCall(r.Context(), req.BotToken, "setWebhook", hook, nil); err != nil {
		writeError(w, http.StatusBadRequest, "telegram_refused", err.Error())
		return
	}
	if err := d.gdb.WithContext(r.Context()).Save(&line).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "failed", err.Error())
		return
	}
	d.ensureSecretStore().set(userID, tgSecretApp, tgTokenPrefix+line.ID, req.BotToken)
	writeJSON(w, http.StatusCreated, d.telegramLineView(&line))
}

// GET /api/telegram/lines
func (d *Daemon) listTelegramLines(w http.ResponseWriter, r *http.Request) {
	var lines []models.TelegramLine
	withoutApp(d.gdb.WithContext(r.Context()), r).Where("user_id = ?", userIDOf(r.Context())).Order("created_at").Find(&lines)
	out := make([]map[string]any, 0, len(lines))
	for i := range lines {
		out = append(out, d.telegramLineView(&lines[i]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"lines": out})
}

// PATCH /api/telegram/lines/{line_id} {enabled}
func (d *Daemon) toggleTelegramLine(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	var line models.TelegramLine
	if d.gdb.WithContext(r.Context()).First(&line, "id = ? AND user_id = ?", chi.URLParam(r, "line_id"), userIDOf(r.Context())).Error != nil {
		writeError(w, http.StatusNotFound, "not_found", "no such Telegram bot")
		return
	}
	d.gdb.WithContext(r.Context()).Model(&line).Update("enabled", req.Enabled)
	line.Enabled = req.Enabled
	writeJSON(w, http.StatusOK, d.telegramLineView(&line))
}

type tgUpdate struct {
	UpdateID      int64      `json:"update_id"`
	Message       *tgMessage `json:"message"`
	EditedMessage *tgMessage `json:"edited_message"`
}

type tgMessage struct {
	MessageID      int64 `json:"message_id"`
	ReplyToMessage *struct {
		MessageID int64  `json:"message_id"`
		Text      string `json:"text"`
		Caption   string `json:"caption"`
	} `json:"reply_to_message"`
	From struct {
		FirstName string `json:"first_name"`
		LastName  string `json:"last_name"`
		Username  string `json:"username"`
	} `json:"from"`
	Chat struct {
		ID   int64  `json:"id"`
		Type string `json:"type"`
	} `json:"chat"`
	Text    string           `json:"text"`
	Caption string           `json:"caption"`
	Photo   []map[string]any `json:"photo"`
	Voice   *struct {
		FileID string `json:"file_id"`
	} `json:"voice"`
	Audio *struct {
		FileID string `json:"file_id"`
	} `json:"audio"`
	Document *struct {
		FileName string `json:"file_name"`
		FileID   string `json:"file_id"`
		MimeType string `json:"mime_type"`
	} `json:"document"`
	Location *struct {
		Latitude  float64 `json:"latitude"`
		Longitude float64 `json:"longitude"`
	} `json:"location"`
	Contact *struct {
		PhoneNumber string `json:"phone_number"`
		FirstName   string `json:"first_name"`
	} `json:"contact"`
	Video     *struct{} `json:"video"`
	VideoNote *struct{} `json:"video_note"`
	Animation *struct{} `json:"animation"`
	Sticker   *struct{} `json:"sticker"`
}

func tgMessageText(u *tgUpdate) string {
	m := *u.Message
	m.Text, m.Caption = customerWords(m.Text), customerWords(m.Caption)
	if m.Document != nil {
		doc := *m.Document
		doc.FileName = customerWords(doc.FileName)
		m.Document = &doc
	}
	switch {
	case strings.HasPrefix(strings.TrimSpace(m.Text), "/start"):
		return "[the customer opened the chat with the company's Telegram bot: welcome them as a first contact]"
	case strings.TrimSpace(m.Text) != "":
		return strings.TrimSpace(m.Text)
	case m.Voice != nil || m.Audio != nil:
		return "[the customer sent a voice message you cannot listen to: ask them kindly to write it]"
	case len(m.Photo) > 0:
		if c := strings.TrimSpace(m.Caption); c != "" {
			return "[the customer sent a photo with this caption] " + c
		}
		return "[the customer sent a photo you cannot see: ask them kindly to describe it]"
	case m.Document != nil:
		return strings.TrimSpace(fmt.Sprintf("[the customer sent a file: %s] %s", m.Document.FileName, m.Caption))
	case m.Location != nil:
		return fmt.Sprintf("[the customer shared a location: (%.5f, %.5f)]", m.Location.Latitude, m.Location.Longitude)
	case m.Contact != nil:
		return fmt.Sprintf("[the customer shared a phone number: %s (%s)]", customerWords(m.Contact.PhoneNumber), customerWords(m.Contact.FirstName))
	case m.Video != nil || m.VideoNote != nil || m.Animation != nil:
		return attachmentNote("video", map[string]any{"caption": m.Caption})
	case m.Sticker != nil:
		return attachmentNote("sticker", map[string]any{})
	}
	return ""
}

// POST /api/public/telegram/{line_id} — updates from Telegram.
func (d *Daemon) telegramInbound(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(io.LimitReader(r.Body, waMaxBody))
	var line models.TelegramLine
	if d.gdb.WithContext(r.Context()).First(&line, "id = ?", chi.URLParam(r, "line_id")).Error != nil || line.SecretToken == "" ||
		subtle.ConstantTimeCompare([]byte(line.SecretToken), []byte(r.Header.Get("X-Telegram-Bot-Api-Secret-Token"))) != 1 {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	w.WriteHeader(http.StatusOK)
	var u tgUpdate
	if !line.Enabled || json.Unmarshal(raw, &u) != nil {
		return
	}
	if e := u.EditedMessage; e != nil && e.Chat.Type == "private" && chanEditsOn() {
		if d.gdb.WithContext(r.Context()).Create(&models.WhatsAppSeen{MessageID: fmt.Sprintf("tg:%s:%d", line.ID, u.UpdateID), CreatedAt: time.Now().UTC()}).Error == nil {
			safego.Go("server.telegramEdit", func() {
				d.telegramEdit(line, strconv.FormatInt(e.Chat.ID, 10), customerWords(strings.TrimSpace(e.From.FirstName+" "+e.From.LastName)), chanKey("tg", tgID(e.MessageID)), firstNonEmpty(e.Text, e.Caption))
			})
		}
		return
	}
	if u.Message == nil || u.Message.Chat.Type != "private" {
		return
	}
	text := tgMessageText(&u)
	if text == "" {
		return
	}
	seen := fmt.Sprintf("tg:%s:%d", line.ID, u.UpdateID)
	if d.gdb.WithContext(r.Context()).Create(&models.WhatsAppSeen{MessageID: seen, CreatedAt: time.Now().UTC()}).Error != nil {
		return
	}
	name := customerWords(strings.TrimSpace(u.Message.From.FirstName + " " + u.Message.From.LastName))
	chatID := strconv.FormatInt(u.Message.Chat.ID, 10)
	in := chanIn{ID: chanKey("tg", tgID(u.Message.MessageID))}
	if q := u.Message.ReplyToMessage; q != nil {
		in.Quoted, in.QuotedText = chanKey("tg", tgID(q.MessageID)), customerWords(firstNonEmpty(q.Text, q.Caption))
	}
	if strings.TrimSpace(u.Message.Text) == "" && (u.Message.Voice != nil || u.Message.Audio != nil) {
		fileID := ""
		if u.Message.Voice != nil {
			fileID = u.Message.Voice.FileID
		} else {
			fileID = u.Message.Audio.FileID
		}
		go func() {
			defer safego.Recover("server.telegramInbound")
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			text, voice := d.telegramVoice(ctx, line.UserID, line.AppID, d.tgToken(&line), fileID)
			d.telegramDeliver(line, chatID, name, in, text, voice...)
		}()
		return
	}
	if doc := u.Message.Document; doc != nil && doc.FileID != "" && chanDocumentsOn() {
		caption := u.Message.Caption
		go func() {
			defer safego.Recover("server.telegramInbound")
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			read := text
			var kept []sessionstore.BlobRef
			if data, err := telegramFile(ctx, d.tgToken(&line), doc.FileID); err == nil {
				if note := documentNote(doc.FileName, doc.MimeType, data); note != "" {
					read = strings.TrimSpace(note + " " + customerWords(caption))
				}
				if ref := d.keepCustomerFile(ctx, data, doc.MimeType, doc.FileName); ref != nil {
					kept = append(kept, *ref)
				}
			}
			d.telegramDeliver(line, chatID, name, in, read, kept...)
		}()
		return
	}
	if len(u.Message.Photo) > 0 {
		fileID, caption := telegramLargestPhoto(u.Message.Photo), u.Message.Caption
		go func() {
			defer safego.Recover("server.telegramInbound")
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			data, err := telegramFile(ctx, d.tgToken(&line), fileID)
			img := (*sessionstore.BlobRef)(nil)
			if err == nil {
				img = d.keepCustomerImage(ctx, data)
			}
			if img == nil {
				d.telegramDeliver(line, chatID, name, in, text)
				return
			}
			d.telegramDeliver(line, chatID, name, in, photoText(caption), *img)
		}()
		return
	}
	safego.Go("server.telegramDeliver", func() { d.telegramDeliver(line, chatID, name, in, text) })
}

func tgID(n int64) string {
	if n == 0 {
		return ""
	}
	return strconv.FormatInt(n, 10)
}

func (d *Daemon) telegramDeliver(line models.TelegramLine, chatID, name string, in chanIn, text string, images ...sessionstore.BlobRef) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_ = tgCall(ctx, d.tgToken(&line), "sendChatAction", map[string]any{"chat_id": chatID, "action": "typing"}, nil)
	var th models.TelegramThread
	found := d.gdb.WithContext(ctx).Where("line_id = ? AND chat_id = ?", line.ID, chatID).Order("created_at desc").Limit(1).Find(&th).Error == nil && th.ID != ""
	legacy := ""
	if found {
		legacy = th.SessionID
	}
	sid, err := d.customerSession(ctx, line.UserID, line.AppID, line.Identity, telegramCustomerKey(chatID), name, "", "telegram", legacy)
	if err != nil {
		return
	}
	if !found {
		// Only what is answered from now on goes out here, never the conversation's old replies.
		th = models.TelegramThread{ID: uuid.NewString(), LineID: line.ID, UserID: line.UserID, ChatID: chatID, Name: name, SessionID: sid, SentUpTo: d.sessionLength(sid), CreatedAt: time.Now().UTC()}
		if err := d.gdb.WithContext(ctx).Create(&th).Error; err != nil {
			return
		}
	} else if th.SessionID != sid {
		d.gdb.WithContext(ctx).Model(&th).Updates(map[string]any{"session_id": sid, "sent_up_to": d.sessionLength(sid)})
		th.SessionID = sid
	}
	d.gdb.WithContext(ctx).Model(&th).Updates(map[string]any{"last_inbound": time.Now().UTC(), "name": firstNonEmpty(name, th.Name)})
	seq, err := d.appendCustomerMessageIn(ctx, th.SessionID, line.AppID, line.UserID, in, text, images)
	if err == nil && d.sessionRunner != nil && d.sessionRunner.IsRunning(th.SessionID) {
		lateArrival(th.SessionID)
	}
	if err == nil && d.deskPaused(ctx, th.SessionID) {
		d.deskHeld(line.UserID, line.AppID, th.SessionID, firstNonEmpty(name, th.Name), text)
	}
	if err == nil && !d.customerMayWrite(line.UserID, line.AppID, th.SessionID, "telegram", th.ChatID, firstNonEmpty(name, th.Name, th.ChatID)) {
		return
	}
	if err == nil && d.deskRefuses(ctx, line.UserID, line.AppID, th.SessionID, text) {
		return
	}
	if err != nil || d.sessionRunner == nil || d.sessionRunner.IsRunning(th.SessionID) || d.deskPaused(ctx, th.SessionID) || d.holdsCustomerTurn(ctx, line.UserID, line.AppID, th.SessionID) {
		return
	}
	startTurnSettled(th.SessionID, seq, func(seq uint64) {
		ctx := context.Background()
		if d.sessionRunner.IsRunning(th.SessionID) {
			lateArrival(th.SessionID)
			return
		}
		if d.deskPaused(ctx, th.SessionID) || d.holdsCustomerTurn(ctx, line.UserID, line.AppID, th.SessionID) {
			return
		}
		d.runTurnAsyncMsg(th.SessionID, line.AppID, line.UserID, d.wakeJWT(ctx, line.UserID, ""), "", "", "", "", "", seq)
	})
}

func (d *Daemon) telegramReplyAfterTurn(ctx context.Context, sessionID string) {
	if d.gdb == nil || !d.gdb.Migrator().HasTable(&models.TelegramThread{}) {
		return
	}
	var th models.TelegramThread
	if persistdb.Absent(d.gdb, "telegram_threads", "session_id", sessionID) || d.gdb.WithContext(ctx).Where("session_id = ?", sessionID).Order("last_inbound desc").Limit(1).Find(&th).Error != nil || th.ID == "" {
		return
	}
	var line models.TelegramLine
	if d.gdb.WithContext(ctx).First(&line, "id = ?", th.LineID).Error != nil || !line.Enabled {
		if d.logger != nil {
			d.logger.Warn("telegram: reply not sent, the conversation's line is off", "line", th.LineID, "session", sessionID)
		}
		return
	}
	texts, upTo := d.assistantTextsSince(sessionID, th.SentUpTo)
	texts = d.shapeCustomerReplies(ctx, ownerOf(line.UserID), sessionID, texts)
	if d.deskBlocked(ctx, sessionID) {
		d.gdb.WithContext(ctx).Model(&th).Update("sent_up_to", upTo)
		return
	}
	token := d.tgToken(&line)
	var pace humanPacer
	for i, bubble := range attachChoices(humanBubbles(texts, d.appAllowsEmoji(ctx, line.AppID))) {
		bubble, target := d.chanReplyTo(sessionID, bubble)
		bubble, opts := splitChoices(bubble)
		if bubble == "" && len(opts) > 0 {
			bubble, opts = numberedChoices("", opts), nil
		}
		if bubble == "" {
			continue
		}
		pace.before(ctx, i, bubble, func() {
			_ = tgCall(ctx, token, "sendChatAction", map[string]any{"chat_id": th.ChatID, "action": "typing"}, nil)
		})
		parts := splitRunes(bubble, tgMaxText)
		for j, part := range parts {
			body := map[string]any{"chat_id": th.ChatID, "text": part}
			if j == len(parts)-1 && len(opts) > 0 {
				body["reply_markup"] = tgKeyboard(opts)
			}
			if quote := chanQuoteOn("tg", target); j == 0 && quote != "" {
				if n, perr := strconv.ParseInt(quote, 10, 64); perr == nil {
					body["reply_parameters"] = map[string]any{"message_id": n, "allow_sending_without_reply": true}
				}
			}
			var id sentID
			err := sentOK(tgCall(ctx, token, "sendMessage", body, &id))
			if err == nil {
				d.chanRefAdd(sessionID, chanRef{ID: chanKey("tg", string(id)), Dir: "out", Sum: chanRefSum(part)})
			}
			if err != nil {
				if d.logger != nil {
					d.logger.Warn("telegram: reply not sent", "line", line.ID, "err", err.Error())
				}
				d.deskNotice(line.UserID, line.AppID, sessionID, NoticeMessageFailed, map[string]string{"contact": d.contactName(ctx, line.UserID, sessionID)})
				return
			}
		}
	}
	d.gdb.WithContext(ctx).Model(&th).Update("sent_up_to", upTo)
}

func tgKeyboard(opts []string) map[string]any {
	rows := make([][]map[string]any, 0, len(opts))
	for _, o := range opts {
		rows = append(rows, []map[string]any{{"text": o}})
	}
	return map[string]any{"keyboard": rows, "one_time_keyboard": true, "resize_keyboard": true}
}
