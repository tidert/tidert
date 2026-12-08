package server

import (
	"context"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

func chanReactionsOn() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("FLUXRT_CHANNEL_REACTIONS")), "on")
}

func (d *Daemon) reactionNote(sid, emoji, target string) (string, bool) {
	r, found, pending := d.chanRefPending(sid, target)
	switch {
	case found && r.Dir == "out":
		return "[the customer reacted " + emoji + " to your message: \"" + r.Sum + "\"]", pending
	case found && r.N > 0:
		return "[the customer reacted " + emoji + " to their own message #" + strconv.FormatUint(r.N, 10) + "]", false
	}
	return "[the customer reacted " + emoji + " to one of the messages]", false
}

func (d *Daemon) waReaction(line models.WhatsAppLine, customer, name, target, emoji string) {
	emoji = strings.TrimSpace(emoji)
	if !chanReactionsOn() || emoji == "" || customer == "" || !line.Enabled {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var th models.WhatsAppThread
	if d.gdb.WithContext(ctx).Where("line_id = ? AND customer = ?", line.ID, strings.TrimPrefix(customer, "+")).Order("created_at desc").Limit(1).Find(&th).Error != nil || th.ID == "" {
		return
	}
	note, answers := d.reactionNote(th.SessionID, emoji, target)
	if answers {
		d.whatsappDeliver(line, strings.TrimPrefix(customer, "+"), name, chanIn{}, note)
		return
	}
	_, _, _ = d.appendThreadNote(ctx, line.UserID, th.SessionID, note)
}

func (d *Daemon) metaReaction(page models.MetaPage, platform, customer, name, target, emoji string) {
	emoji = strings.TrimSpace(emoji)
	if !chanReactionsOn() || emoji == "" || customer == "" || !page.Enabled {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	th, ok := d.metaThread(ctx, page, platform, customer, name)
	if !ok {
		return
	}
	note, answers := d.reactionNote(th.SessionID, emoji, target)
	if answers {
		d.metaMessageNamed(page, platform, customer, name, chanIn{}, note, "", "")
		return
	}
	_, _, _ = d.appendThreadNote(ctx, page.UserID, th.SessionID, note)
}
