package server

import (
	"context"
	"net/http"
)

// ContactDesk is what a business may add around the conversations its contacts open on a channel (WhatsApp,
// Telegram, Messenger, a web page, the phone): keep the agent silent on a conversation it handles by hand, refuse a
// contact, be told when a contact could not be reached or writes too much. The runtime ships no desk. Without one the
// agent answers every contact, nobody is told, and a message the owner writes into a contact's conversation is
// refused rather than mistaken for the contact's. A build that adds a desk registers it with UseContactDesk.
type ContactDesk interface {
	// Paused says whether the agent stays silent on this conversation. Held receives each message the contact sends
	// meanwhile.
	Paused(ctx context.Context, sessionID string) bool
	Held(owner, appID, sessionID, name, text string)
	// Refuses says whether this message of the contact must not reach the agent.
	Refuses(ctx context.Context, owner, appID, sessionID, text string) bool
	// Blocked says whether the agent's answers on this conversation must not reach the contact.
	Blocked(ctx context.Context, sessionID string) bool
	// Notice tells the business about a conversation: kind is NoticeMessageFailed or NoticeContactFlood.
	Notice(owner, appID, sessionID, kind string, params map[string]string)
	// OwnerWrites handles a message the owner writes into a contact's conversation and answers the request.
	OwnerWrites(w http.ResponseWriter, r *http.Request, owner, sessionID, text string)
}

const (
	// NoticeMessageFailed: an answer could not be delivered to the contact. Params: "contact".
	NoticeMessageFailed = "message_failed"
	// NoticeContactFlood: the contact went over the hourly message limit. Params: "contact".
	NoticeContactFlood = "contact_flood"
)

var newContactDesk func(*Daemon) ContactDesk

// UseContactDesk registers the desk the daemon builds at start-up. It is called from an init function of the build
// that adds one; a second call replaces the first.
func UseContactDesk(build func(*Daemon) ContactDesk) { newContactDesk = build }

func (d *Daemon) deskPaused(ctx context.Context, sessionID string) bool {
	return d.desk != nil && sessionID != "" && d.desk.Paused(ctx, sessionID)
}

func (d *Daemon) deskHeld(owner, appID, sessionID, name, text string) {
	if d.desk != nil {
		d.desk.Held(owner, appID, sessionID, name, text)
	}
}

func (d *Daemon) deskRefuses(ctx context.Context, owner, appID, sessionID, text string) bool {
	return d.desk != nil && d.desk.Refuses(ctx, owner, appID, sessionID, text)
}

func (d *Daemon) deskBlocked(ctx context.Context, sessionID string) bool {
	return d.desk != nil && d.desk.Blocked(ctx, sessionID)
}

func (d *Daemon) deskNotice(owner, appID, sessionID, kind string, params map[string]string) {
	if d.desk != nil && owner != "" && sessionID != "" {
		d.desk.Notice(owner, appID, sessionID, kind, params)
	}
}

// ownerWritesToContact answers a message the owner writes into a contact's conversation: the desk handles it, and
// without one it is refused, so it is never taken for words of the contact.
func (d *Daemon) ownerWritesToContact(w http.ResponseWriter, r *http.Request, owner, sessionID, text string) {
	if d.desk != nil {
		d.desk.OwnerWrites(w, r, owner, sessionID, text)
		return
	}
	writeError(w, http.StatusConflict, "contact_conversation", "this conversation belongs to a contact on a channel: the agent answers them, and messages of the owner are not accepted here")
}

// contactName is how the business knows the contact of a conversation: their name, else their number.
func (d *Daemon) contactName(ctx context.Context, owner, sessionID string) string {
	name, phone, _ := d.conversationCustomer(ctx, owner, sessionID)
	return firstNonEmpty(name, phone)
}
