package server

import (
	"context"
	"net/url"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm/clause"

	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
)

// CustomerHandle keeps a customer's public name on a channel (Telegram
// username, Instagram or TikTok account), so the business can open them there.
type CustomerHandle struct {
	UserID     string `gorm:"size:128;primaryKey"`
	Channel    string `gorm:"size:16;primaryKey"`
	ExternalID string `gorm:"size:96;primaryKey"`
	Handle     string `gorm:"size:120;not null;default:''"`
	UpdatedAt  time.Time
}

func (CustomerHandle) TableName() string { return "customer_handles" }

var handlesSeen sync.Map

func (d *Daemon) customerHandlesReady() bool {
	if d.gdb == nil {
		return false
	}
	if !d.gdb.Migrator().HasTable(&CustomerHandle{}) {
		_ = d.gdb.AutoMigrate(&CustomerHandle{})
	}
	return d.gdb.Migrator().HasTable(&CustomerHandle{})
}

// rememberHandle keeps the customer's account name as it arrives with a message.
func (d *Daemon) rememberHandle(ctx context.Context, owner, channel, externalID, handle string) {
	handle = strings.TrimPrefix(strings.TrimSpace(handle), "@")
	if owner == "" || externalID == "" || handle == "" || len(handle) > 120 {
		return
	}
	key := owner + "|" + channel + "|" + externalID
	if v, ok := handlesSeen.Load(key); ok && v.(string) == handle {
		return
	}
	if !d.customerHandlesReady() {
		return
	}
	row := CustomerHandle{UserID: owner, Channel: channel, ExternalID: externalID, Handle: handle, UpdatedAt: time.Now().UTC()}
	if d.gdb.WithContext(ctx).Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error == nil {
		handlesSeen.Store(key, handle)
	}
}

func (d *Daemon) customerHandle(ctx context.Context, owner, channel, externalID string) string {
	if externalID == "" || !d.customerHandlesReady() {
		return ""
	}
	var row CustomerHandle
	d.gdb.WithContext(ctx).Where("user_id = ? AND channel = ? AND external_id = ?", owner, channel, externalID).Limit(1).Find(&row)
	return row.Handle
}

// customerContact is where the business reaches a customer: their chat in the app
// they wrote from when it can be opened from outside (WhatsApp, Telegram,
// Instagram, TikTok), else their conversation in the app.
func (d *Daemon) customerContact(ctx context.Context, owner, sessionID, phone string) (link, channel string) {
	conversation := ""
	if d.gdb != nil && sessionID != "" {
		if d.gdb.Migrator().HasTable(&models.WhatsAppThread{}) {
			var t models.WhatsAppThread
			if d.gdb.WithContext(ctx).Where("user_id = ? AND session_id = ?", owner, sessionID).Order("last_inbound desc").Limit(1).Find(&t).Error == nil && t.ID != "" {
				if n := onlyDigits(t.Customer); n != "" {
					return "https://wa.me/" + n, "whatsapp"
				}
			}
		}
		if d.gdb.Migrator().HasTable(&models.TelegramThread{}) {
			var t models.TelegramThread
			if d.gdb.WithContext(ctx).Where("user_id = ? AND session_id = ?", owner, sessionID).Order("last_inbound desc").Limit(1).Find(&t).Error == nil && t.ID != "" {
				if h := d.customerHandle(ctx, owner, "telegram", t.ChatID); h != "" {
					return "https://t.me/" + url.PathEscape(h), "telegram"
				}
				return conversation, "telegram"
			}
		}
		if d.gdb.Migrator().HasTable(&models.MetaThread{}) {
			var t models.MetaThread
			if d.gdb.WithContext(ctx).Where("user_id = ? AND session_id = ?", owner, sessionID).Order("last_inbound desc").Limit(1).Find(&t).Error == nil && t.ID != "" {
				h := d.customerHandle(ctx, owner, t.Platform, t.Customer)
				switch {
				case t.Platform == platformInstagram && h != "":
					return "https://ig.me/m/" + url.PathEscape(h), t.Platform
				case t.Platform == platformTikTok && h != "":
					return "https://www.tiktok.com/@" + url.PathEscape(h), t.Platform
				}
				return conversation, t.Platform
			}
		}
	}
	if n := onlyDigits(phone); n != "" {
		return "https://wa.me/" + n, "whatsapp"
	}
	if conversation != "" {
		return conversation, channelWeb
	}
	return "", ""
}
