package server

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/safego"
)

const chanPresenceTimeout = 10 * time.Second

func chanPresenceOn() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("FLUXRT_CHANNEL_PRESENCE")), "on")
}

func (d *Daemon) waPresence(line models.WhatsAppLine, customer, inID string) {
	if !chanPresenceOn() {
		return
	}
	raw := strings.TrimPrefix(inID, "wa:")
	go func() {
		defer safego.Recover("server.waPresence")
		ctx, cancel := context.WithTimeout(context.Background(), chanPresenceTimeout)
		defer cancel()
		var err error
		if raw == "" {
			return
		}
		token, _ := d.waSecrets(&line)
		err = waGraph(ctx, http.MethodPost, "/"+url.PathEscape(line.PhoneNumberID)+"/messages", token,
			map[string]any{"messaging_product": "whatsapp", "status": "read", "message_id": raw, "typing_indicator": map[string]any{"type": "text"}}, nil)
		if err != nil && d.logger != nil {
			d.logger.Debug("whatsapp: seen and typing not shown", "line", line.ID, "err", err.Error())
		}
	}()
}

func (d *Daemon) metaPresence(page models.MetaPage, th models.MetaThread) {
	if !chanPresenceOn() {
		return
	}
	go func() {
		defer safego.Recover("server.metaPresence")
		ctx, cancel := context.WithTimeout(context.Background(), chanPresenceTimeout)
		defer cancel()
		var err error
		token, _ := d.metaSecrets(&page)
		for _, action := range []string{"mark_seen", "typing_on"} {
			if err = waGraph(ctx, http.MethodPost, "/"+url.PathEscape(page.PageID)+"/messages", token,
				map[string]any{"recipient": map[string]any{"id": th.Customer}, "sender_action": action}, nil); err != nil {
				break
			}
		}
		if err != nil && d.logger != nil {
			d.logger.Debug("meta: seen and typing not shown", "page", page.ID, "err", err.Error())
		}
	}()
}
