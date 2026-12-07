package server

import (
	"context"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
)

type customerThread struct {
	SessionID   string     `json:"session_id"`
	Channel     string     `json:"channel"`
	Name        string     `json:"name"`
	Contact     string     `json:"contact"`
	LastInbound time.Time  `json:"last_inbound"`
	Preview     string     `json:"preview"`
	Paid        int64      `json:"paid"`
	Pending     int64      `json:"pending"`
	Paused      bool       `json:"paused"`
	PausedUntil *time.Time `json:"paused_until,omitempty"`
	// HandedOver names who this person is (family, friend, network, supplier, other) when the agent handed the
	// conversation over to the owner as not a customer.
	HandedOver string `json:"handed_over,omitempty"`
	Currency   string `json:"currency,omitempty"`
}

func (d *Daemon) customerThreadsOf(r *http.Request, userID string) []customerThread {
	ctx := r.Context()
	out := []customerThread{}
	if d.gdb.Migrator().HasTable(&models.WhatsAppThread{}) {
		var wa []models.WhatsAppThread
		d.gdb.WithContext(ctx).Where("user_id = ?", userID).Order("last_inbound desc").Limit(200).Find(&wa)
		for _, t := range wa {
			out = append(out, customerThread{SessionID: t.SessionID, Channel: "whatsapp", Name: t.Name, Contact: "+" + strings.TrimPrefix(t.Customer, "+"), LastInbound: t.LastInbound})
		}
	}
	if d.gdb.Migrator().HasTable(&models.TelegramThread{}) {
		var tg []models.TelegramThread
		d.gdb.WithContext(ctx).Where("user_id = ?", userID).Order("last_inbound desc").Limit(200).Find(&tg)
		for _, t := range tg {
			out = append(out, customerThread{SessionID: t.SessionID, Channel: "telegram", Name: t.Name, LastInbound: t.LastInbound})
		}
	}
	if d.gdb.Migrator().HasTable(&models.MetaThread{}) {
		var mt []models.MetaThread
		d.gdb.WithContext(ctx).Where("user_id = ?", userID).Order("last_inbound desc").Limit(200).Find(&mt)
		for _, t := range mt {
			out = append(out, customerThread{SessionID: t.SessionID, Channel: t.Platform, Name: t.Name, LastInbound: t.LastInbound})
		}
	}
	if d.gdb.Migrator().HasTable(&models.Customer{}) {
		var web []models.Customer
		d.gdb.WithContext(ctx).Where("user_id = ? AND last_channel = ? AND forgotten_at IS NULL", userID, channelWeb).Order("last_contact_at desc").Limit(200).Find(&web)
		for _, c := range web {
			name := c.Name
			out = append(out, customerThread{SessionID: c.SessionID, Channel: channelWeb, Name: name, LastInbound: c.LastContactAt})
		}
	}
	out = d.mergeCustomers(r, userID, out)
	for i := range out {
		out[i].Preview = d.lastMessagePreview(out[i].SessionID)
		out[i].Paused = d.threadPaused(r.Context(), out[i].SessionID)
		if out[i].Paused {
			out[i].PausedUntil = d.ownerStepBackEnd(r.Context(), out[i].SessionID)
			if c := d.threadControl(r.Context(), out[i].SessionID); handedOver(c) {
				out[i].HandedOver = strings.TrimPrefix(c.Reason, handedOverPrefix)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].LastInbound.After(out[j].LastInbound) })
	return out
}

func (d *Daemon) lastMessagePreview(sid string) string {
	st, err := d.sessionStore.State(sid)
	if err != nil || st == nil {
		return ""
	}
	st.RLock()
	defer st.RUnlock()
	for i := len(st.Messages) - 1; i >= 0; i-- {
		m := st.Messages[i]
		if (m.Role == "user" || m.Role == "assistant") && strings.TrimSpace(m.Content) != "" && !m.Internal && !isNoReply(m.Content) && !strings.HasPrefix(strings.TrimSpace(m.Content), "[") {
			text := strings.Join(strings.Fields(strings.TrimPrefix(strings.TrimPrefix(chanRefsVisible(strings.TrimSpace(m.Content)), ownerReplyPrefix), ownerNotePrefix)), " ")
			if r := []rune(text); len(r) > 120 {
				text = string(r[:117]) + "…"
			}
			return text
		}
	}
	return ""
}

// GET /api/customers/threads
func (d *Daemon) listCustomerThreads(w http.ResponseWriter, r *http.Request) {
	userID := userIDOf(r.Context())
	if userID == "" || userID == "anonymous" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in required")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"threads": d.customerThreadsOf(r, userID)})
}

// GET /api/customers/threads/{session_id}
func (d *Daemon) getCustomerThread(w http.ResponseWriter, r *http.Request) {
	userID := userIDOf(r.Context())
	sid := chi.URLParam(r, "session_id")
	var found *customerThread
	for _, t := range d.customerThreadsOf(r, userID) {
		if t.SessionID == sid {
			t := t
			found = &t
			break
		}
	}
	if found == nil {
		writeError(w, http.StatusNotFound, "not_found", "no such customer conversation")
		return
	}
	st, err := d.sessionStore.State(sid)
	msgs := []map[string]any{}
	files := d.customerFilesOf(r.Context(), userID, sid)
	if err == nil && st != nil {
		st.RLock()
		keepEmoji := d.appAllowsEmoji(r.Context(), st.AppID)
		lastPhoto := false
		bySeq := map[uint64]int{}
		for _, m := range st.Messages {
			media := threadMedia(sid, m.Role, m.Attachments, files[m.Seq])
			if (m.Role == "user" || m.Role == "assistant") && ((strings.TrimSpace(m.Content) != "" && !isNoReply(m.Content)) || len(media) > 0) {
				role, text := m.Role, strings.TrimSpace(m.Content)
				if role == "user" && m.Internal {
					// "[#12 · replying to …]": the customer answered a message; it shows on theirs.
					for _, q := range threadQuotes(text) {
						if i, ok := bySeq[q.seq]; ok {
							msgs[i]["reply_to"] = q.view()
						}
					}
					if text = withoutRefNotes(text); text == "" {
						continue
					}
				}
				var quoted uint64
				if role == "assistant" {
					quoted = firstRefMarker(text)
					text = plainChat(choicesVisible(chanRefsVisible(text)))
					if !keepEmoji {
						text = withoutEmoji(text)
					}
				}
				msg := map[string]any{"role": role, "text": text, "ts": m.TsUnixNano / int64(time.Millisecond), "seq": m.Seq}
				switch {
				case role == "user" && strings.HasPrefix(text, ownerReplyPrefix):
					said := strings.TrimPrefix(text, ownerReplyPrefix)
					if mk := chanRefMarker.FindStringSubmatch(said); mk != nil {
						quoted, _ = strconv.ParseUint(mk[1], 10, 64)
						said = said[len(mk[0]):]
					}
					if len(media) > 0 {
						said = strings.TrimSpace(serverNote.ReplaceAllString(said, ""))
					}
					msg["role"], msg["text"] = "owner", said
				case role == "user" && strings.HasPrefix(text, ownerNotePrefix):
					msg["role"], msg["event"], msg["text"] = "event", "owner_note", strings.TrimPrefix(text, ownerNotePrefix)
				case role == "user" && len(media) > 0:
					// What the customer sent shows itself; the note the agent read stays out.
					msg["text"] = strings.TrimSpace(serverNote.ReplaceAllString(text, ""))
				case role == "user" && strings.HasPrefix(text, "["):
					kind := customerEventKind(text)
					if kind == "photo" && lastPhoto {
						continue
					}
					msg["role"], msg["event"], msg["text"] = "event", kind, strings.TrimSpace(serverNote.ReplaceAllString(text, ""))
					if kind == "location" {
						if at := sharedLocation(text); at != nil {
							msg["location"] = at
						}
					}
				}
				if len(media) > 0 {
					msg["media"] = media
				}
				if quoted > 0 {
					msg["reply_to"] = map[string]any{"seq": quoted}
				}
				lastPhoto = hasPhoto(media)
				bySeq[m.Seq] = len(msgs)
				msgs = append(msgs, msg)
			}
		}
		st.RUnlock()
	}
	writeJSON(w, http.StatusOK, map[string]any{"thread": found, "messages": msgs})
}

var serverNote = regexp.MustCompile(`\[[^\]]*\]`)

var locationMark = regexp.MustCompile(`shared a location:\s*([^\]]*?)\s*\((-?\d{1,3}(?:\.\d+)?),\s*(-?\d{1,3}(?:\.\d+)?)\)\s*([^\]]*)\]`)

func sharedLocation(text string) map[string]any {
	m := locationMark.FindStringSubmatch(text)
	if m == nil {
		return nil
	}
	lat, err1 := strconv.ParseFloat(m[2], 64)
	lng, err2 := strconv.ParseFloat(m[3], 64)
	if err1 != nil || err2 != nil || lat < -90 || lat > 90 || lng < -180 || lng > 180 {
		return nil
	}
	out := map[string]any{"lat": lat, "lng": lng}
	if place := strings.TrimSpace(strings.TrimSpace(m[1]) + " " + strings.TrimSpace(m[4])); place != "" {
		out["place"] = place
	}
	return out
}

// threadQuoteNote reads the note left when a customer answers a message:
// "[#12 · replying to your message: "…"]".
var threadQuoteNote = regexp.MustCompile(`^\[#(\d{1,12}) · replying to (your message|their own message #(\d{1,12})|this earlier message|an earlier message)(?:: "(.*)")?\]$`)

type threadQuote struct {
	seq    uint64
	target uint64
	who    string
	text   string
}

func (q threadQuote) view() map[string]any {
	out := map[string]any{"who": q.who}
	if q.target > 0 {
		out["seq"] = q.target
	}
	if q.text != "" {
		out["text"] = q.text
	}
	return out
}

func threadQuotes(text string) []threadQuote {
	var out []threadQuote
	for _, l := range strings.Split(text, "\n") {
		m := threadQuoteNote.FindStringSubmatch(strings.TrimSpace(l))
		if m == nil {
			continue
		}
		seq, _ := strconv.ParseUint(m[1], 10, 64)
		q := threadQuote{seq: seq, text: m[4], who: "unknown"}
		switch {
		case m[2] == "your message":
			q.who = "business"
		case m[3] != "":
			q.who = "customer"
			q.target, _ = strconv.ParseUint(m[3], 10, 64)
		}
		out = append(out, q)
	}
	return out
}

// firstRefMarker finds the customer's message an agent's reply answers ("↩#12").
func firstRefMarker(text string) uint64 {
	m := chanRefStray.FindString(text)
	if m == "" {
		return 0
	}
	n, _ := strconv.ParseUint(strings.TrimLeft(strings.TrimSpace(m), "↩# "), 10, 64)
	return n
}

func customerEventKind(text string) string {
	low := strings.ToLower(text)
	switch {
	case strings.HasPrefix(low, "[payment received"):
		return "payment_received"
	case strings.HasPrefix(low, "[payment reminder"):
		return "reminder"
	case strings.HasPrefix(low, "[follow-up"), strings.HasPrefix(low, "[after delivery"):
		return "follow_up"
	case strings.HasPrefix(low, "[phone call"):
		return "call"
	case strings.HasPrefix(low, "[the payment of"):
		return "payment_failed"
	case strings.Contains(low, "voice message"):
		return "voice"
	case strings.Contains(low, "photo"):
		return "photo"
	case strings.Contains(low, "shared a location"):
		return "location"
	case strings.Contains(low, "opened the chat"):
		return "opened"
	case strings.Contains(low, "sent a file"):
		return "file"
	}
	return "note"
}

func (d *Daemon) mergeCustomers(r *http.Request, userID string, threads []customerThread) []customerThread {
	bySession := map[string]int{}
	out := make([]customerThread, 0, len(threads))
	for _, t := range threads {
		if i, ok := bySession[t.SessionID]; ok {
			if t.LastInbound.After(out[i].LastInbound) {
				out[i].LastInbound, out[i].Channel = t.LastInbound, t.Channel
			}
			if out[i].Contact == "" {
				out[i].Contact = t.Contact
			}
			out[i].Name = firstNonEmpty(out[i].Name, t.Name)
			continue
		}
		bySession[t.SessionID] = len(out)
		out = append(out, t)
	}
	if !d.gdb.Migrator().HasTable(&models.Customer{}) {
		return out
	}
	var customers []models.Customer
	d.gdb.WithContext(r.Context()).Where("user_id = ?", userID).Order("last_contact_at desc").Limit(300).Find(&customers)
	for _, c := range customers {
		if i, ok := bySession[c.SessionID]; ok {
			out[i].Name = firstNonEmpty(out[i].Name, c.Name)
			if c.LastContactAt.After(out[i].LastInbound) {
				out[i].LastInbound = c.LastContactAt
				if c.LastChannel != "" {
					out[i].Channel = c.LastChannel
				}
			}
			continue
		}
		contact := ""
		if strings.HasPrefix(c.Key, "tel:") {
			contact = strings.TrimPrefix(c.Key, "tel:")
		}
		bySession[c.SessionID] = len(out)
		out = append(out, customerThread{SessionID: c.SessionID, Channel: firstNonEmpty(c.LastChannel, "phone"), Name: c.Name, Contact: contact, LastInbound: c.LastContactAt})
	}
	return out
}

// ownerStepBackEnd is when the agent comes back in a conversation the owner answered from the phone; nil when
// the owner took it over by hand, which lasts until they give it back.
func (d *Daemon) ownerStepBackEnd(ctx context.Context, sessionID string) *time.Time {
	var c models.CustomerThreadControl
	if d.gdb.WithContext(ctx).Where("session_id = ?", sessionID).Limit(1).Find(&c).Error != nil || !c.Paused || c.Reason != ownerPhoneReason {
		return nil
	}
	pause := ownerPhonePause
	if p, set := d.ownerReplyPauseOf(ctx, c.UserID); set {
		pause = p
	}
	end := c.UpdatedAt.Add(pause)
	return &end
}
