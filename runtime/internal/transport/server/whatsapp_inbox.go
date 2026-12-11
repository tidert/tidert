package server

import (
	"context"
	"encoding/json"
	"time"

	persistdb "github.com/tidert/tidert/runtime/internal/infrastructure/persistence/db"

	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

// A customer's message is kept from its arrival until it is in their conversation, so a restart in between
// never loses it: at boot, what is still waiting is handled again.

const (
	waInboxReplayWindow = 6 * time.Hour
	waInboxKeepFor      = 48 * time.Hour
)

func (d *Daemon) waInboxKeep(ctx context.Context, kind, key, lineID string, raw []byte) {
	if d.gdb == nil || key == "" || len(raw) == 0 {
		return
	}
	d.gdb.WithContext(ctx).Create(&models.WhatsAppInbox{MessageID: key, Kind: kind, LineID: lineID, Raw: string(raw), CreatedAt: time.Now().UTC()})
}

// waInboxKeepMeta keeps a message from Meta as a one-message webhook, ready to be handled again as it came.
func (d *Daemon) waInboxKeepMeta(ctx context.Context, line models.WhatsAppLine, m any, name string) {
	msg, err := json.Marshal(m)
	if err != nil {
		return
	}
	var head struct {
		ID   string `json:"id"`
		From string `json:"from"`
	}
	_ = json.Unmarshal(msg, &head)
	raw, err := json.Marshal(map[string]any{"entry": []any{map[string]any{"changes": []any{map[string]any{"value": map[string]any{
		"metadata": map[string]any{"phone_number_id": line.PhoneNumberID},
		"contacts": []any{map[string]any{"wa_id": head.From, "profile": map[string]any{"name": name}}},
		"messages": []json.RawMessage{msg},
	}}}}}})
	if err != nil {
		return
	}
	d.waInboxKeep(ctx, "wa", chanKey("wa", head.ID), line.ID, raw)
}

// waInboxDone marks a message as in its conversation.
func (d *Daemon) waInboxDone(key string) {
	if d.gdb == nil || key == "" {
		return
	}
	d.gdb.Model(&models.WhatsAppInbox{}).Where("message_id = ? AND done_at IS NULL", key).Update("done_at", time.Now().UTC())
}

// replayWhatsAppInbox handles again, once at boot, every message that arrived but never reached its
// conversation, and clears the ones handled long ago. Each is marked done before it is handled: a message
// that broke the daemon never breaks it again at every boot.
func (d *Daemon) replayWhatsAppInbox(ctx context.Context) {
	ctx = persistdb.Background(ctx)
	if d.gdb == nil || !d.gdb.WithContext(ctx).Migrator().HasTable(&models.WhatsAppInbox{}) {
		return
	}
	d.gdb.WithContext(ctx).Where("created_at < ?", time.Now().UTC().Add(-waInboxKeepFor)).Delete(&models.WhatsAppInbox{})
	var rows []models.WhatsAppInbox
	d.gdb.WithContext(ctx).Where("done_at IS NULL AND created_at > ?", time.Now().UTC().Add(-waInboxReplayWindow)).Order("created_at").Limit(500).Find(&rows)
	replayed := 0
	for _, r := range rows {
		d.waInboxDone(r.MessageID)
		if d.replayInboxRow(ctx, r) {
			replayed++
		}
	}
	if replayed > 0 && d.logger != nil {
		d.logger.Info("customers: replayed the messages a restart had left on the way", "count", replayed)
	}
}

func (d *Daemon) replayInboxRow(ctx context.Context, r models.WhatsAppInbox) (ok bool) {
	defer func() {
		if rec := recover(); rec != nil {
			ok = false
			if d.logger != nil {
				d.logger.Error("customers: a kept message could not be replayed", "key", r.MessageID, "panic", rec)
			}
		}
	}()
	switch r.Kind {
	case "zernio":
		return false
	default:
		var line models.WhatsAppLine
		var in waInbound
		if d.gdb.WithContext(ctx).Where("id = ?", r.LineID).Limit(1).Find(&line).Error != nil || line.ID == "" || json.Unmarshal([]byte(r.Raw), &in) != nil {
			return false
		}
		d.whatsappHandleIn(ctx, line, in, true)
		return true
	}
}
