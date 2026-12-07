package server

import (
	"context"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
)

const alertChannelDropped = "channel_disconnected"

// channelAlerts open the business's connections.
var channelAlerts = map[string]bool{alertChannelDropped: true}

func init() {
	for k := range channelAlerts {
		alertKinds[k] = true
	}
}

func channelDropRef(id string) string { return "chandrop:" + id }

// tellChannelDropped tells the owner the platform itself cut a channel they had on: their customers there are
// answered by no one until they connect it again.
func (d *Daemon) tellChannelDropped(ctx context.Context, lines []models.WhatsAppLine, pages []models.MetaPage) {
	for _, l := range lines {
		d.ownerAlert(l.UserID, l.AppID, "", channelDropRef(l.ID), alertChannelDropped, map[string]string{"platform": "WhatsApp", "name": "+" + strings.TrimPrefix(l.Number, "+")})
	}
	for _, p := range pages {
		platform, name := "Facebook", p.PageName
		if p.PageID == "" && p.InstagramID != "" {
			platform, name = "Instagram", "@"+strings.TrimPrefix(p.InstagramTag, "@")
		}
		d.ownerAlert(p.UserID, p.AppID, "", channelDropRef(p.ID), alertChannelDropped, map[string]string{"platform": platform, "name": firstNonEmpty(name, "—")})
	}
}

// channelAlertsSweep closes what was told once it no longer holds: the channel connected again or removed, the
// refusal gone.
func (d *Daemon) channelAlertsSweep(ctx context.Context) {
	if d.gdb == nil || !d.gdb.Migrator().HasTable(&models.OwnerAlert{}) {
		return
	}
	kinds := make([]string, 0, len(channelAlerts))
	for k := range channelAlerts {
		kinds = append(kinds, k)
	}
	var open []models.OwnerAlert
	d.gdb.WithContext(ctx).Where("kind IN ? AND done_at IS NULL", kinds).Limit(500).Find(&open)
	for _, a := range open {
		var still int64
		if id, ok := strings.CutPrefix(a.Reference, "chandrop:"); ok {
			var off int64
			d.gdb.WithContext(ctx).Model(&models.WhatsAppLine{}).Where("id = ? AND user_id = ? AND enabled = ?", id, a.UserID, false).Count(&off)
			still += off
			if d.gdb.Migrator().HasTable(&models.MetaPage{}) {
				d.gdb.WithContext(ctx).Model(&models.MetaPage{}).Where("id = ? AND user_id = ? AND enabled = ?", id, a.UserID, false).Count(&off)
				still += off
			}
		}
		if still == 0 {
			d.closeAlerts(ctx, a.UserID, a.Reference)
		}
	}
}
