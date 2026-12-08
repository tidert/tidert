package server

import (
	"context"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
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
