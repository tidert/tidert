package server

import (
	"context"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/attachments"
	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
)

// mirrorAttachments writes each file a user sends into the session's
// attachments/ folder the moment the message is recorded, whatever way it
// came (a new message, one injected while the agent works, a card's photos),
// so an agent can open or work on it at once, not only at its next turn.
func (d *Daemon) mirrorAttachments() {
	if d.sessionStore == nil || d.blobStore == nil {
		return
	}
	if _, err := d.sessionStore.SubscribeAll(func(ev sessionstore.Event) {
		if ev.Type != sessionstore.EventUserMessage || ev.Message == nil || len(ev.Message.Attachments) == 0 || ev.SessionID == "" {
			return
		}
		st, err := d.sessionStore.State(ev.SessionID)
		if err != nil || st == nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		attachments.Materialize(ctx, d.blobStore, st.Snapshot())
	}); err != nil && d.logger != nil {
		d.logger.Warn("attachments: live mirror not started", "err", err.Error())
	}
}
