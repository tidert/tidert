package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/sessionstore"
)

const (
	ownerMediaMax  = 16 << 20
	ownerMediaLink = 24 * time.Hour
)

const (
	mediaPhoto = "photo"
	mediaVideo = "video"
	mediaAudio = "audio"
	mediaFile  = "file"
)

func ownerMediaKind(mime string) string {
	m := strings.ToLower(strings.TrimSpace(strings.SplitN(mime, ";", 2)[0]))
	switch {
	case strings.HasPrefix(m, "image/"):
		return mediaPhoto
	case m == "video/mp4" || m == "video/3gpp":
		return mediaVideo
	case m == "audio/mpeg" || m == "audio/mp4" || m == "audio/aac" || m == "audio/amr" || m == "audio/ogg" || m == "audio/x-m4a" || m == "audio/m4a":
		return mediaAudio
	}
	return mediaFile
}

// A photo or a file the owner sends reaches the customer's app through a link
// only that app can use: signed, for one file, for a day.
func (d *Daemon) mediaLinkKey() []byte {
	mac := hmac.New(sha256.New, d.previewKey())
	mac.Write([]byte("customer-media"))
	return mac.Sum(nil)
}

func (d *Daemon) mediaLinkSig(hash, mime, name string, exp int64) string {
	mac := hmac.New(sha256.New, d.mediaLinkKey())
	mac.Write([]byte(hash + "|" + mime + "|" + name + "|" + strconv.FormatInt(exp, 10)))
	return hex.EncodeToString(mac.Sum(nil))
}

func (d *Daemon) mediaLink(ref sessionstore.BlobRef, now time.Time) string {
	exp := now.Add(ownerMediaLink).Unix()
	q := url.Values{"m": {ref.Mime}, "e": {strconv.FormatInt(exp, 10)}, "s": {d.mediaLinkSig(ref.Hash, ref.Mime, ref.Name, exp)}}
	if ref.Name != "" {
		q.Set("n", ref.Name)
	}
	return d.publicAPIBase() + "/api/public/customer-media/" + ref.Hash + "?" + q.Encode()
}

// GET /api/public/customer-media/{hash}?m=&n=&e=&s= — what a customer's app fetches.
func (d *Daemon) serveCustomerMedia(w http.ResponseWriter, r *http.Request) {
	hash := chi.URLParam(r, "hash")
	q := r.URL.Query()
	exp, _ := strconv.ParseInt(q.Get("e"), 10, 64)
	mime, name := q.Get("m"), q.Get("n")
	want := d.mediaLinkSig(hash, mime, name, exp)
	if d.blobStore == nil || !isHexHash(hash) || exp < time.Now().Unix() || !hmac.Equal([]byte(want), []byte(q.Get("s"))) {
		http.NotFound(w, r)
		return
	}
	rc, err := d.blobStore.Get(r.Context(), hash)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer rc.Close()
	w.Header().Set("Content-Type", firstNonEmpty(mime, "application/octet-stream"))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	if name != "" {
		w.Header().Set("Content-Disposition", "inline; filename*=UTF-8''"+url.PathEscape(name))
	}
	_, _ = io.Copy(w, rc)
}

// POST /api/customers/threads/{session_id}/media (form: file, caption, reply_to)
func (d *Daemon) sendCustomerMedia(w http.ResponseWriter, r *http.Request) {
	userID := userIDOf(r.Context())
	th, ok := d.ownedThread(r, userID)
	if !ok || d.blobStore == nil {
		writeError(w, http.StatusNotFound, "not_found", "no such customer conversation")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, ownerMediaMax+1<<20)
	if err := r.ParseMultipartForm(ownerMediaMax); err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "the file is larger than 16 MB")
		return
	}
	file, head, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "no_file", "choose a photo or a file")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, ownerMediaMax+1))
	if err != nil || len(data) == 0 || len(data) > ownerMediaMax {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "the file is larger than 16 MB")
		return
	}
	caption := strings.TrimSpace(r.FormValue("caption"))
	if len([]rune(caption)) > ownerTextMax {
		writeError(w, http.StatusBadRequest, "bad_request", "the message is too long")
		return
	}
	mime, name := head.Header.Get("Content-Type"), head.Filename
	voice := r.FormValue("voice") == "1"
	if voice {
		ogg, err := toVoiceNote(r.Context(), data)
		if err != nil {
			if d.logger != nil {
				d.logger.Warn("conversations: a voice message could not be prepared", "err", err.Error())
			}
			writeError(w, http.StatusUnprocessableEntity, "voice_unavailable", "the voice message could not be prepared, send it again or write")
			return
		}
		data, mime, name = ogg, "audio/ogg", "message-vocal.ogg"
	}
	ref := d.keepCustomerFile(r.Context(), data, mime, name)
	if ref == nil {
		writeError(w, http.StatusInternalServerError, "failed", "the file could not be kept")
		return
	}
	kind := ownerMediaKind(ref.Mime)
	if voice {
		kind = mediaVoice
	}
	if kind == mediaPhoto {
		ref.Name = ""
	} else if ref.Name == "" {
		ref.Name = kind
	}
	if err := d.sendMediaToCustomer(r.Context(), userID, th.SessionID, *ref, kind, caption); err != nil {
		// 422, not 502: the proxy in front would replace a 502 by its own page.
		writeError(w, http.StatusUnprocessableEntity, "not_sent", err.Error())
		return
	}
	note := "[" + kind + "]"
	if kind == mediaFile {
		note = "[document " + ref.Name + "]"
	}
	kept := ownerReplyPrefix + strings.TrimSpace(note+" "+caption)
	if replyTo, _ := strconv.ParseUint(r.FormValue("reply_to"), 10, 64); replyTo > 0 {
		kept = ownerReplyPrefix + "↩#" + strconv.FormatUint(replyTo, 10) + " " + strings.TrimSpace(note+" "+caption)
	}
	seq, _, err := d.appendThreadNote(r.Context(), userID, th.SessionID, kept)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed", err.Error())
		return
	}
	d.recordCustomerFiles(r.Context(), userID, th.SessionID, seq, []sessionstore.BlobRef{*ref})
	writeJSON(w, http.StatusOK, map[string]any{"sent": true})
}

func (d *Daemon) sendMediaToCustomer(ctx context.Context, userID, sessionID string, ref sessionstore.BlobRef, kind, caption string) error {
	link := d.mediaLink(ref, time.Now())
	voice := kind == mediaVoice
	if voice {
		kind = mediaAudio
	}
	photo := kind == mediaPhoto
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
		if photo {
			return d.waImage(ctx, line, wa.Customer, link, caption)
		}
		if kind == mediaVideo || kind == mediaAudio {
			token, _ := d.waSecrets(&line)
			media := map[string]any{"link": link}
			if kind == mediaVideo && caption != "" {
				media["caption"] = caption
			}
			body := map[string]any{"messaging_product": "whatsapp", "recipient_type": "individual", "to": strings.TrimPrefix(wa.Customer, "+"), "type": kind, kind: media}
			if err := sentOK(waGraph(ctx, http.MethodPost, "/"+url.PathEscape(line.PhoneNumberID)+"/messages", token, body, nil)); err != nil {
				return err
			}
			if kind == mediaVideo {
				return nil
			}
			if strings.TrimSpace(caption) != "" {
				return d.waText(ctx, line, wa.Customer, caption)
			}
			return nil
		}
		token, _ := d.waSecrets(&line)
		body := map[string]any{"messaging_product": "whatsapp", "recipient_type": "individual", "to": strings.TrimPrefix(wa.Customer, "+"), "type": "document",
			"document": map[string]any{"link": link, "filename": ref.Name, "caption": caption}}
		return sentOK(waGraph(ctx, http.MethodPost, "/"+url.PathEscape(line.PhoneNumberID)+"/messages", token, body, nil))
	}
	var tg models.TelegramThread
	if d.gdb.Migrator().HasTable(&models.TelegramThread{}) &&
		d.gdb.WithContext(ctx).Where("session_id = ? AND user_id = ?", sessionID, userID).Order("last_inbound desc").Limit(1).Find(&tg).Error == nil && tg.ID != "" {
		var line models.TelegramLine
		if d.gdb.WithContext(ctx).First(&line, "id = ?", tg.LineID).Error != nil || !line.Enabled {
			return errors.New("this Telegram bot is no longer connected")
		}
		method, field := "sendDocument", "document"
		switch {
		case photo:
			method, field = "sendPhoto", "photo"
		case kind == mediaVideo:
			method, field = "sendVideo", "video"
		case kind == mediaAudio && strings.HasPrefix(strings.ToLower(ref.Mime), "audio/ogg"):
			method, field = "sendVoice", "voice"
		case kind == mediaAudio:
			method, field = "sendAudio", "audio"
		}
		body := map[string]any{"chat_id": tg.ChatID, field: link}
		if caption != "" {
			body["caption"] = caption
		}
		return tgCall(ctx, d.tgToken(&line), method, body, nil)
	}
	if th, page, ok := d.metaThreadOf(ctx, userID, sessionID); ok {
		if time.Since(th.LastInbound) > waReplyWindow {
			return errors.New("Facebook and Instagram only let you write within 24 hours of the customer's last message")
		}
		if photo {
			return d.metaImage(ctx, page, th, link, caption)
		}
		metaType := mediaFile
		if (kind == mediaVideo || kind == mediaAudio) && th.Platform != platformTikTok {
			metaType = kind
		}
		token, _ := d.metaSecrets(&page)
		msg := map[string]any{"attachment": map[string]any{"type": metaType, "payload": map[string]any{"url": link, "is_reusable": true}}}
		if err := metaSend(ctx, page, token, map[string]any{"id": th.Customer}, msg); err != nil {
			return err
		}
		if caption != "" {
			return d.metaText(ctx, page, th, caption)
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
				text := caption
				if !photo {
					text = strings.TrimSpace(caption + "\n" + ref.Name + " : " + link)
				}
				msg := &sessionstore.MessagePayload{Role: "assistant", Content: text}
				if photo {
					msg.Attachments = []sessionstore.BlobRef{ref}
				}
				_, err := d.sessionStore.AppendDurable(ctxA, sessionstore.Event{Type: sessionstore.EventAssistantMessage, SessionID: sessionID, AppID: appID, UserID: visitor, Message: msg})
				return err
			}
		}
	}
	return errors.New("no customer conversation here")
}
