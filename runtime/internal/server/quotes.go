package server

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/identity"
	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/strutil"
)

const (
	quotesExtraKey  = "quotes"
	maxQuotes       = 5
	maxQuoteRunes   = 1500
	recentQuoteRows = 3
)

type quoteRef struct {
	AppID     string `json:"app_id"`
	SessionID string `json:"session_id"`
	Seq       uint64 `json:"seq"`
}

type quote struct {
	AppID      string `json:"app_id"`
	SessionID  string `json:"session_id"`
	Seq        uint64 `json:"seq"`
	AuthorKind string `json:"author_kind"`
	Handle     string `json:"handle,omitempty"`
	Name       string `json:"name,omitempty"`
	Text       string `json:"text"`
	Ts         string `json:"ts,omitempty"`
	Source     string `json:"source"`
	SourceName string `json:"source_name,omitempty"`
}

func (d *Daemon) resolveQuotes(ctx context.Context, userID string, refs []quoteRef) []quote {
	out := make([]quote, 0, len(refs))
	seen := map[string]bool{}
	for _, ref := range refs {
		if len(out) >= maxQuotes {
			break
		}
		key := ref.SessionID + "#" + strconv.FormatUint(ref.Seq, 10)
		if seen[key] {
			continue
		}
		seen[key] = true
		if q, ok := d.resolveQuote(ctx, userID, ref); ok {
			out = append(out, q)
		}
	}
	return out
}

func (d *Daemon) resolveQuote(ctx context.Context, userID string, ref quoteRef) (quote, bool) {
	if ref.SessionID == "" || ref.Seq == 0 || userID == "" {
		return quote{}, false
	}
	owner, appID, err := d.sessionOwnerApp(ref.SessionID)
	if err != nil || owner != userID || (ref.AppID != "" && ref.AppID != appID) {
		return quote{}, false
	}
	res, err := sessionstore.ReadJSONL(d.sessionPaths.EventsFile(ref.SessionID), sessionstore.JSONLBestEffort, "")
	if err != nil {
		return quote{}, false
	}
	events := quotedTurnMessage(res.Events, ref.Seq)
	for _, ev := range events {
		text := strings.TrimSpace(ev.Message.Content)
		if text == "" {
			for _, p := range ev.Message.Parts {
				if p.Type == sessionstore.PartTypeText {
					text += p.Text
				}
			}
			text = strings.TrimSpace(text)
		}
		if text == "" {
			return quote{}, false
		}
		q := quote{AppID: appID, SessionID: ref.SessionID, Seq: ref.Seq, Text: clipRunes(text, maxQuoteRunes)}
		if ev.TsUnixNano > 0 {
			q.Ts = time.Unix(0, ev.TsUnixNano).UTC().Format(time.RFC3339)
		}
		author, authorApp := agentAuthorOf(ev.Message.Extra)
		switch {
		case author != "":
			q.AuthorKind, q.Handle = "agent", author
			if _, rerr := d.identityOrNil(ctx, userID, author); rerr != nil && authorApp != "" {
				if id := d.defaultIdentityOrNil(ctx, userID, authorApp); id != nil {
					q.Handle, q.Name = id.Handle, id.Name
				}
			}
		case ev.Type == sessionstore.EventAssistantMessage:
			q.AuthorKind = "agent"
			if id := d.speakerOfSession(ctx, userID, ref.SessionID, appID); id != nil {
				q.Handle, q.Name = id.Handle, id.Name
			}
		default:
			q.AuthorKind = "human"
		}
		if q.AuthorKind == "agent" && q.Name == "" {
			q.Name = d.agentNameFor(ctx, userID, q.Handle, appID)
		}
		if def := d.manifestOrNil(ctx, appID); def != nil && def.Channel != nil {
			q.Source, q.SourceName = "channel", def.App.Name
		} else {
			q.Source = "direct"
			if id := d.speakerOfSession(ctx, userID, ref.SessionID, appID); id != nil {
				q.SourceName = id.Name
			}
		}
		return q, true
	}
	return quote{}, false
}

func quotedTurnMessage(events []sessionstore.Event, seq uint64) []sessionstore.Event {
	isMsg := func(ev *sessionstore.Event) bool {
		return ev.Message != nil && (ev.Type == sessionstore.EventUserMessage || ev.Type == sessionstore.EventAssistantMessage)
	}
	for i := range events {
		if events[i].Seq != seq {
			continue
		}
		if isMsg(&events[i]) {
			return events[i : i+1]
		}
		corr := events[i].CorrelationID
		if corr == "" {
			return nil
		}
		var last *sessionstore.Event
		for j := i; j < len(events); j++ {
			if events[j].CorrelationID == corr && events[j].Type == sessionstore.EventAssistantMessage && events[j].Message != nil {
				last = &events[j]
			}
		}
		if last == nil {
			return nil
		}
		return []sessionstore.Event{*last}
	}
	return nil
}

func (d *Daemon) manifestOrNil(ctx context.Context, appID string) *schema.AppDefinition {
	if d.appMgr == nil {
		return nil
	}
	def, err := d.appMgr.GetManifest(ctx, appID)
	if err != nil {
		return nil
	}
	return def
}

func agentAuthorOf(extra map[string]any) (string, string) {
	raw, ok := extra[sessionstore.AgentAuthorExtraKey]
	if !ok {
		return "", ""
	}
	switch a := raw.(type) {
	case *sessionstore.AgentAuthor:
		return strings.TrimPrefix(a.Handle, "@"), a.App
	case sessionstore.AgentAuthor:
		return strings.TrimPrefix(a.Handle, "@"), a.App
	case map[string]any:
		h, _ := a["handle"].(string)
		app, _ := a["app"].(string)
		return strings.TrimPrefix(h, "@"), app
	}
	return "", ""
}

func (d *Daemon) identityOrNil(ctx context.Context, userID, handle string) (*models.AgentIdentity, error) {
	if d.gdb == nil {
		return nil, identity.ErrNotFound
	}
	return identity.New(d.gdb).Resolve(ctx, userID, handle)
}

func (d *Daemon) defaultIdentityOrNil(ctx context.Context, userID, appID string) *models.AgentIdentity {
	if d.gdb == nil || appID == "" {
		return nil
	}
	id, err := identity.New(d.gdb).DefaultForApp(ctx, userID, appID)
	if err != nil {
		return nil
	}
	return id
}

func (d *Daemon) speakerOfSession(ctx context.Context, userID, sessionID, appID string) *models.AgentIdentity {
	if d.gdb == nil {
		return nil
	}
	store := identity.New(d.gdb)
	var rows []models.SessionIdentity
	d.gdb.WithContext(ctx).Where("session_id = ? AND user_id = ?", sessionID, userID).Limit(1).Find(&rows)
	if len(rows) > 0 {
		if id, err := store.Get(ctx, userID, rows[0].IdentityID); err == nil {
			return id
		}
	}
	if id, err := store.DefaultForApp(ctx, userID, appID); err == nil {
		return id
	}
	return nil
}

func (d *Daemon) agentNameFor(ctx context.Context, userID, handle, appID string) string {
	if d.gdb == nil || handle == "" {
		return handle
	}
	if id, err := identity.New(d.gdb).Resolve(ctx, userID, handle); err == nil {
		return id.Name
	}
	return handle
}

func clipRunes(s string, n int) string { return strutil.ClipRunes(s, n) }

func quotesContext(quotes []quote) string {
	if len(quotes) == 0 {
		return ""
	}
	var b strings.Builder
	for _, q := range quotes {
		who := "the user"
		if q.AuthorKind == "agent" {
			who = q.Name
			if q.Handle != "" {
				who += " (@" + q.Handle + ")"
			}
		}
		where := ""
		switch {
		case q.Source == "channel" && q.SourceName != "":
			where = " in #" + q.SourceName
		case q.Source == "direct" && q.SourceName != "":
			where = " in a direct conversation with " + q.SourceName
		}
		when := ""
		if t, err := time.Parse(time.RFC3339, q.Ts); err == nil {
			when = ", " + t.Format("2006-01-02 15:04")
		}
		fmt.Fprintf(&b, "[Quoted message from %s%s%s]\n%s\n[End of quote]\n\n", who, where, when, q.Text)
	}
	return b.String()
}

func quotesExtra(quotes []quote) map[string]any {
	if len(quotes) == 0 {
		return nil
	}
	return map[string]any{quotesExtraKey: quotes}
}

func quotesFromExtra(extra map[string]any) []quote {
	raw, ok := extra[quotesExtraKey]
	if !ok {
		return nil
	}
	buf, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var out []quote
	_ = json.Unmarshal(buf, &out)
	return out
}

func (d *Daemon) rememberQuotes(ctx context.Context, sessionID, userID string, quotes []quote) {
	if d.gdb == nil || len(quotes) == 0 {
		return
	}
	buf, err := json.Marshal(quotes)
	if err != nil {
		return
	}
	d.gdb.WithContext(ctx).Create(&models.MessageQuote{SessionID: sessionID, UserID: userID, Quotes: string(buf), CreatedAt: time.Now().UTC()})
}

func (d *Daemon) recentQuotesContext(sessionID string) string {
	if d.gdb == nil || sessionID == "" {
		return ""
	}
	var rows []models.MessageQuote
	d.gdb.Where("session_id = ?", sessionID).Order("created_at desc").Limit(recentQuoteRows).Find(&rows)
	if len(rows) == 0 {
		return ""
	}
	var all []quote
	for i := len(rows) - 1; i >= 0; i-- {
		var qs []quote
		if json.Unmarshal([]byte(rows[i].Quotes), &qs) == nil {
			all = append(all, qs...)
		}
	}
	if len(all) == 0 {
		return ""
	}
	return "The user quoted these messages earlier in this conversation; use them as context:\n\n" + quotesContext(all)
}

var agentQuoteToken = regexp.MustCompile(`\[m:(\d{1,12})\]`)

func (d *Daemon) agentQuotesIn(ctx context.Context, userID, channelSession, channelApp, text string) (string, []quote) {
	matches := agentQuoteToken.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return text, nil
	}
	refs := make([]quoteRef, 0, len(matches))
	for _, m := range matches {
		seq, err := strconv.ParseUint(m[1], 10, 64)
		if err == nil && seq > 0 {
			refs = append(refs, quoteRef{AppID: channelApp, SessionID: channelSession, Seq: seq})
		}
	}
	quotes := d.resolveQuotes(ctx, userID, refs)
	clean := strings.TrimSpace(agentQuoteToken.ReplaceAllString(text, ""))
	return clean, quotes
}
