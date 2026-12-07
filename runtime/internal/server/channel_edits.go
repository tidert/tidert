package server

import (
	"context"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
)

func chanEditsOn() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("FLUXRT_CHANNEL_EDITS")), "on")
}

func (d *Daemon) editNote(sid, key, text string, deleted bool) (string, bool) {
	text = strings.Join(strings.Fields(customerWords(text)), " ")
	old, found, latest := d.chanRefEdit(sid, key, text)
	which := "one of their messages"
	if found && old.N > 0 {
		which = "their message #" + strconv.FormatUint(old.N, 10)
	}
	if deleted {
		if found && old.Sum != "" {
			return "[the customer deleted " + which + ": \"" + old.Sum + "\"]", false
		}
		return "[the customer deleted " + which + "]", false
	}
	if text == "" {
		return "", false
	}
	return "[the customer edited " + which + ", it now says: \"" + text + "\"]", latest
}

func (d *Daemon) chanEditApply(ctx context.Context, userID, sid, key, text string, deleted bool, deliver func(note string)) {
	note, answer := d.editNote(sid, key, text, deleted)
	if note == "" {
		return
	}
	if answer {
		deliver(note)
		return
	}
	_, _, _ = d.appendThreadNote(ctx, userID, sid, note)
}

func (d *Daemon) waEdit(line models.WhatsAppLine, customer, name, key, text string, deleted bool) {
	customer = strings.TrimPrefix(customer, "+")
	if !chanEditsOn() || customer == "" || !line.Enabled {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var th models.WhatsAppThread
	if d.gdb.WithContext(ctx).Where("line_id = ? AND customer = ?", line.ID, customer).Order("created_at desc").Limit(1).Find(&th).Error != nil || th.ID == "" {
		return
	}
	d.chanEditApply(ctx, line.UserID, th.SessionID, key, text, deleted, func(note string) { d.whatsappDeliver(line, customer, name, chanIn{}, note) })
}

func (d *Daemon) metaEdit(page models.MetaPage, platform, customer, name, key, text string, deleted bool) {
	if !chanEditsOn() || customer == "" || !page.Enabled {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	th, ok := d.metaThread(ctx, page, platform, customer, name)
	if !ok {
		return
	}
	d.chanEditApply(ctx, page.UserID, th.SessionID, key, text, deleted, func(note string) {
		d.metaMessageNamed(page, platform, customer, name, chanIn{}, note, "", "")
	})
}

func (d *Daemon) telegramEdit(line models.TelegramLine, chatID, name, key, text string) {
	if !chanEditsOn() || chatID == "" || !line.Enabled {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var th models.TelegramThread
	if d.gdb.WithContext(ctx).Where("line_id = ? AND chat_id = ?", line.ID, chatID).Order("created_at desc").Limit(1).Find(&th).Error != nil || th.ID == "" {
		return
	}
	d.chanEditApply(ctx, line.UserID, th.SessionID, key, text, false, func(note string) { d.telegramDeliver(line, chatID, name, chanIn{}, note) })
}

func chanStoriesOn() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("FLUXRT_CHANNEL_STORIES")), "on")
}
