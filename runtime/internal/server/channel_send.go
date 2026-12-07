package server

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
)

const (
	waButtonBody     = 1024
	ownerPhoneReason = "owner_phone"
	ownerPhonePause  = 30 * time.Minute
)

func (d *Daemon) waTextRef(ctx context.Context, line models.WhatsAppLine, to, text, quote, quoteText string) (string, error) {
	token, _ := d.waSecrets(&line)
	return waSendTextRef(ctx, line.PhoneNumberID, token, to, text, quote)
}

func (d *Daemon) waText(ctx context.Context, line models.WhatsAppLine, to, text string) error {
	_, err := d.waTextRef(ctx, line, to, text, "", "")
	return err
}

func (d *Daemon) waImageRef(ctx context.Context, line models.WhatsAppLine, to, link, caption string) (string, error) {
	token, _ := d.waSecrets(&line)
	body := map[string]any{"messaging_product": "whatsapp", "recipient_type": "individual", "to": strings.TrimPrefix(to, "+"), "type": "image",
		"image": map[string]any{"link": link, "caption": caption}}
	var id sentID
	err := sentOK(waGraph(ctx, http.MethodPost, "/"+url.PathEscape(line.PhoneNumberID)+"/messages", token, body, &id))
	return string(id), err
}

func (d *Daemon) waImage(ctx context.Context, line models.WhatsAppLine, to, link, caption string) error {
	_, err := d.waImageRef(ctx, line, to, link, caption)
	return err
}

func (d *Daemon) waChoicesRef(ctx context.Context, line models.WhatsAppLine, to, text string, opts []string, quote, quoteText string) (string, error) {
	if text != "" && len([]rune(text)) <= waButtonBody && choicesFit(opts, chanButtonsMax, chanButtonRunes) {
		buttons := make([]map[string]any, 0, len(opts))
		for i, o := range opts {
			buttons = append(buttons, map[string]any{"type": "reply", "reply": map[string]any{"id": "c" + strconv.Itoa(i+1), "title": o}})
		}
		body := map[string]any{"messaging_product": "whatsapp", "recipient_type": "individual", "to": strings.TrimPrefix(to, "+"), "type": "interactive",
			"interactive": map[string]any{"type": "button", "body": map[string]any{"text": text}, "action": map[string]any{"buttons": buttons}}}
		if quote != "" {
			body["context"] = map[string]any{"message_id": quote}
		}
		token, _ := d.waSecrets(&line)
		var sid sentID
		err := sentOK(waGraph(ctx, http.MethodPost, "/"+url.PathEscape(line.PhoneNumberID)+"/messages", token, body, &sid))
		if err == nil {
			return string(sid), nil
		}
		if d.logger != nil {
			d.logger.Warn("whatsapp: buttons refused, sent as a numbered list", "line", line.ID, "err", err.Error())
		}
	}
	return d.waTextRef(ctx, line, to, numberedChoices(text, opts), quote, quoteText)
}

func (d *Daemon) metaTextRef(ctx context.Context, page models.MetaPage, th models.MetaThread, text string) (string, error) {
	token, _ := d.metaSecrets(&page)
	body := map[string]any{"recipient": map[string]any{"id": th.Customer}, "message": map[string]any{"text": text}, "messaging_type": "RESPONSE"}
	var id sentID
	err := sentOK(waGraph(ctx, http.MethodPost, "/"+url.PathEscape(page.PageID)+"/messages", token, body, &id))
	return string(id), err
}

func (d *Daemon) metaText(ctx context.Context, page models.MetaPage, th models.MetaThread, text string) error {
	_, err := d.metaTextRef(ctx, page, th, text)
	return err
}

func (d *Daemon) metaImage(ctx context.Context, page models.MetaPage, th models.MetaThread, link, caption string) error {
	token, _ := d.metaSecrets(&page)
	msg := map[string]any{"attachment": map[string]any{"type": "image", "payload": map[string]any{"url": link, "is_reusable": true}}}
	if err := metaSend(ctx, page, token, map[string]any{"id": th.Customer}, msg); err != nil {
		return err
	}
	_ = metaSend(ctx, page, token, map[string]any{"id": th.Customer}, map[string]any{"text": caption})
	return nil
}

func (d *Daemon) metaChoicesRef(ctx context.Context, page models.MetaPage, th models.MetaThread, text string, opts []string) (string, error) {
	if len(opts) == 0 {
		return d.metaTextRef(ctx, page, th, text)
	}
	quick := make([]map[string]any, 0, len(opts))
	for _, o := range opts {
		quick = append(quick, map[string]any{"content_type": "text", "title": o, "payload": o})
	}
	token, _ := d.metaSecrets(&page)
	body := map[string]any{"recipient": map[string]any{"id": th.Customer}, "message": map[string]any{"text": text, "quick_replies": quick}, "messaging_type": "RESPONSE"}
	var sid sentID
	err := sentOK(waGraph(ctx, http.MethodPost, "/"+url.PathEscape(page.PageID)+"/messages", token, body, &sid))
	if err == nil {
		return string(sid), nil
	}
	if d.logger != nil {
		d.logger.Warn("meta: quick replies refused, sent as a numbered list", "page", page.ID, "err", err.Error())
	}
	return d.metaTextRef(ctx, page, th, numberedChoices(text, opts))
}

func (d *Daemon) metaCommentReply(ctx context.Context, page models.MetaPage, th models.MetaThread, comment, text string) error {
	token, _ := d.metaSecrets(&page)
	return metaSend(ctx, page, token, map[string]any{"comment_id": comment}, map[string]any{"text": text})
}

func (d *Daemon) metaPublicReply(ctx context.Context, page models.MetaPage, th models.MetaThread, comment string) {
	token, _ := d.metaSecrets(&page)
	path := "/" + url.PathEscape(comment) + "/comments"
	if th.Platform == platformInstagram {
		path = "/" + url.PathEscape(comment) + "/replies"
	}
	_ = waGraph(ctx, http.MethodPost, path, token, map[string]any{"message": metaPublicAnswer}, nil)
}

func (d *Daemon) ownerPauseOver(ctx context.Context, c models.CustomerThreadControl) bool {
	if c.Reason != ownerPhoneReason {
		return false
	}
	pause := ownerPhonePause
	if p, set := d.ownerReplyPauseOf(ctx, c.UserID); set {
		pause = p
	}
	return time.Since(c.UpdatedAt) > pause
}

func (d *Daemon) returnToAllowed(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return false
	}
	origin := u.Scheme + "://" + u.Host
	if web, err := url.Parse(d.webBase()); err == nil && web.Scheme+"://"+web.Host == origin {
		return true
	}
	if d.cfg == nil {
		return false
	}
	for _, o := range d.cfg.Server.CORSOrigins {
		if strings.TrimRight(o, "/") == origin {
			return true
		}
	}
	return false
}
