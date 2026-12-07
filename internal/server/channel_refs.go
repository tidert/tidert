package server

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	chanRefsFilename = "channel_refs.json"
	chanRefsKeep     = 300
	chanRefsSumRunes = 140
	chanRefsFlushIn  = 2 * time.Second
	chanRefsIdle     = time.Hour
	chanRefsSweepAt  = 2000
)

const chanRefsRule = "MESSAGE NUMBERS: each customer message is followed by a note like [#123] that gives its number, and [#123 · replying to ...] tells you which earlier message they answer, so you know exactly what they mean. " +
	"When one of your messages answers an older message of theirs, or they asked several things in a row, you may start that message with ↩#123, the number of the message you answer: they see your message as a reply to theirs. " +
	"Do it only when it helps them follow, never on every message, and never write these numbers any other way."

var chanRefMarker = regexp.MustCompile(`^\s*↩\s*#?(\d{1,12})\s*`)
var chanRefStray = regexp.MustCompile(`\s*↩\s*#?\d{1,12}\b`)

type chanIn struct {
	ID         string
	Quoted     string
	QuotedText string
}

type chanRef struct {
	N   uint64 `json:"n,omitempty"`
	ID  string `json:"id"`
	Dir string `json:"dir"`
	Sum string `json:"sum,omitempty"`
	At  int64  `json:"at"`
}

type chanRefBook struct {
	mu      sync.Mutex
	refs    []chanRef
	used    time.Time
	pending bool
}

var chanRefBooks sync.Map

func chanRefsOn() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("FLUXRT_CHANNEL_REFS")), "on")
}

func chanRefSum(text string) string {
	text = strings.Join(strings.Fields(strings.NewReplacer("[", "(", "]", ")").Replace(text)), " ")
	if r := []rune(text); len(r) > chanRefsSumRunes {
		text = string(r[:chanRefsSumRunes-1]) + "…"
	}
	return text
}

func (d *Daemon) chanRefsPath(sid string) string {
	if d.sessionPaths.Root == "" || sid == "" {
		return ""
	}
	return filepath.Join(d.sessionPaths.SessionDir(sid), chanRefsFilename)
}

func (d *Daemon) chanRefBook(sid string) *chanRefBook {
	if v, ok := chanRefBooks.Load(sid); ok {
		b := v.(*chanRefBook)
		b.mu.Lock()
		b.used = time.Now()
		b.mu.Unlock()
		return b
	}
	b := &chanRefBook{used: time.Now()}
	if p := d.chanRefsPath(sid); p != "" {
		if raw, err := os.ReadFile(p); err == nil {
			_ = json.Unmarshal(raw, &b.refs)
		}
	}
	if v, loaded := chanRefBooks.LoadOrStore(sid, b); loaded {
		return v.(*chanRefBook)
	}
	d.chanRefsSweep()
	return b
}

func (d *Daemon) chanRefsSweep() {
	n := 0
	chanRefBooks.Range(func(_, _ any) bool {
		n++
		return n <= chanRefsSweepAt
	})
	if n <= chanRefsSweepAt {
		return
	}
	cut := time.Now().Add(-chanRefsIdle)
	chanRefBooks.Range(func(k, v any) bool {
		b := v.(*chanRefBook)
		b.mu.Lock()
		idle := !b.pending && b.used.Before(cut)
		b.mu.Unlock()
		if idle {
			chanRefBooks.Delete(k)
		}
		return true
	})
}

func (d *Daemon) chanRefAdd(sid string, r chanRef) {
	if !chanRefsOn() || sid == "" || r.ID == "" {
		return
	}
	b := d.chanRefBook(sid)
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, old := range b.refs {
		if old.ID == r.ID && old.Dir == r.Dir {
			return
		}
	}
	r.At = time.Now().Unix()
	b.refs = append(b.refs, r)
	if len(b.refs) > chanRefsKeep {
		b.refs = append([]chanRef(nil), b.refs[len(b.refs)-chanRefsKeep:]...)
	}
	if !b.pending {
		b.pending = true
		time.AfterFunc(chanRefsFlushIn, func() { d.chanRefsFlush(sid, b) })
	}
}

func (d *Daemon) chanRefsFlush(sid string, b *chanRefBook) {
	b.mu.Lock()
	raw, err := json.Marshal(b.refs)
	b.pending = false
	b.mu.Unlock()
	p := d.chanRefsPath(sid)
	if err != nil || p == "" {
		return
	}
	dir := filepath.Dir(p)
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return
	}
	tmp, err := os.CreateTemp(dir, ".channel_refs.tmp.*")
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return
	}
	if tmp.Close() != nil {
		return
	}
	if err := os.Rename(tmp.Name(), p); err != nil && d.logger != nil {
		d.logger.Warn("channel refs: not saved", "session", sid, "err", err.Error())
	}
}

func (d *Daemon) chanRefFind(sid string, match func(chanRef) bool) (chanRef, bool) {
	if !chanRefsOn() || sid == "" {
		return chanRef{}, false
	}
	b := d.chanRefBook(sid)
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := len(b.refs) - 1; i >= 0; i-- {
		if match(b.refs[i]) {
			return b.refs[i], true
		}
	}
	return chanRef{}, false
}

func (d *Daemon) chanRefsActive(sid string) bool {
	if !chanRefsOn() || sid == "" {
		return false
	}
	v, ok := chanRefBooks.Load(sid)
	if !ok {
		return false
	}
	b := v.(*chanRefBook)
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.refs) > 0
}

func (d *Daemon) chanInNote(sid string, seq uint64, in chanIn) string {
	note := "[#" + strconv.FormatUint(seq, 10)
	if in.Quoted != "" {
		q, ok := d.chanRefFind(sid, func(r chanRef) bool { return r.ID == in.Quoted })
		switch {
		case ok && q.Dir == "out":
			note += " · replying to your message: \"" + q.Sum + "\""
		case ok && q.N > 0:
			note += " · replying to their own message #" + strconv.FormatUint(q.N, 10) + ": \"" + q.Sum + "\""
		case strings.TrimSpace(in.QuotedText) != "":
			note += " · replying to this earlier message: \"" + chanRefSum(in.QuotedText) + "\""
		default:
			note += " · replying to an earlier message"
		}
	}
	return note + "]"
}

func (d *Daemon) chanReplyTo(sid, bubble string) (string, chanRef) {
	if !chanRefsOn() {
		return bubble, chanRef{}
	}
	var target chanRef
	if m := chanRefMarker.FindStringSubmatch(bubble); m != nil {
		bubble = bubble[len(m[0]):]
		if n, err := strconv.ParseUint(m[1], 10, 64); err == nil && n > 0 {
			target, _ = d.chanRefFind(sid, func(r chanRef) bool { return r.Dir == "in" && r.N == n })
		}
	}
	return strings.TrimSpace(chanRefStray.ReplaceAllString(bubble, "")), target
}

func chanRefsVisible(text string) string {
	if !strings.Contains(text, "↩") {
		return text
	}
	return strings.TrimSpace(chanRefStray.ReplaceAllString(text, ""))
}

type sentID string

func (s *sentID) UnmarshalJSON(raw []byte) error {
	var v struct {
		ID        any `json:"id"`
		MessageID any `json:"message_id"`
		Messages  []struct {
			ID string `json:"id"`
		} `json:"messages"`
		Data struct {
			MessageID string `json:"messageId"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &v) != nil {
		return nil
	}
	str := func(x any) string {
		switch t := x.(type) {
		case string:
			return t
		case float64:
			return strconv.FormatInt(int64(t), 10)
		}
		return ""
	}
	switch {
	case len(v.Messages) > 0 && v.Messages[0].ID != "":
		*s = sentID(v.Messages[0].ID)
	case v.Data.MessageID != "":
		*s = sentID(v.Data.MessageID)
	case str(v.MessageID) != "":
		*s = sentID(str(v.MessageID))
	case str(v.ID) != "":
		*s = sentID(str(v.ID))
	}
	return nil
}

func chanKey(kind, id string) string {
	if id == "" {
		return ""
	}
	return kind + ":" + id
}

func chanQuoteOn(kind string, target chanRef) string {
	if id, ok := strings.CutPrefix(target.ID, kind+":"); ok {
		return id
	}
	return ""
}

func sentOK(err error) error {
	var syntax *json.SyntaxError
	var kind *json.UnmarshalTypeError
	if errors.As(err, &syntax) || errors.As(err, &kind) {
		return nil
	}
	return err
}

var chanRefNoteLine = regexp.MustCompile(`^\[#\d{1,12}( · .*)?\]$`)

func withoutRefNotes(text string) string {
	if !strings.Contains(text, "[#") {
		return text
	}
	lines := strings.Split(text, "\n")
	kept := lines[:0]
	for _, l := range lines {
		if !chanRefNoteLine.MatchString(strings.TrimSpace(l)) {
			kept = append(kept, l)
		}
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

func (d *Daemon) chanRefPending(sid, id string) (chanRef, bool, bool) {
	if !chanRefsOn() || sid == "" || id == "" {
		return chanRef{}, false, false
	}
	b := d.chanRefBook(sid)
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := len(b.refs) - 1; i >= 0; i-- {
		if b.refs[i].ID != id {
			continue
		}
		for _, later := range b.refs[i+1:] {
			if later.Dir == "in" {
				return b.refs[i], true, false
			}
		}
		return b.refs[i], true, b.refs[i].Dir == "out"
	}
	return chanRef{}, false, false
}

func (d *Daemon) chanRefEdit(sid, id, text string) (chanRef, bool, bool) {
	if !chanRefsOn() || sid == "" || id == "" {
		return chanRef{}, false, false
	}
	b := d.chanRefBook(sid)
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := len(b.refs) - 1; i >= 0; i-- {
		if b.refs[i].ID != id {
			continue
		}
		old := b.refs[i]
		if text != "" {
			b.refs[i].Sum = chanRefSum(text)
		}
		latest := old.Dir == "in"
		for _, later := range b.refs[i+1:] {
			if later.Dir == "in" {
				latest = false
			}
		}
		return old, true, latest
	}
	return chanRef{}, false, false
}
