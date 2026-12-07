package preview

import (
	"context"
	"sync"
	"time"
)

type Store struct {
	mu       sync.Mutex
	sessions map[key]*state
}

type key struct{ app, session string }

const (
	maxErrors      = 50
	maxQueued      = 8
	staleAfter     = 90 * time.Second
	commandTimeout = 15 * time.Second
)

type RuntimeError struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
	Source  string `json:"source,omitempty"`
	Line    int    `json:"line,omitempty"`
	Column  int    `json:"column,omitempty"`
	Stack   string `json:"stack,omitempty"`
	Count   int    `json:"count,omitempty"`
}

type Element struct {
	Ref   string `json:"ref"`
	Role  string `json:"role"`
	Text  string `json:"text,omitempty"`
	Level int    `json:"level,omitempty"`
	Name  string `json:"name,omitempty"`
	Value string `json:"value,omitempty"`
	Href  string `json:"href,omitempty"`
}

type Request struct {
	Method     string `json:"method"`
	URL        string `json:"url"`
	Status     int    `json:"status,omitempty"`
	Ok         bool   `json:"ok,omitempty"`
	DurationMs int    `json:"ms,omitempty"`
	Size       int    `json:"size,omitempty"`
	Type       string `json:"type,omitempty"`
	Body       string `json:"body,omitempty"` // JSON/text response, bounded
	Error      string `json:"error,omitempty"`
}

type LogLine struct {
	Level string `json:"level"`
	Text  string `json:"text"`
}

type Layout struct {
	OverflowX   int      `json:"overflow_x,omitempty"`
	TinyText    int      `json:"tiny_text,omitempty"`
	LowContrast int      `json:"low_contrast,omitempty"`
	Samples     []string `json:"samples,omitempty"`
}

type Detail struct {
	Ref      string            `json:"ref"`
	Tag      string            `json:"tag,omitempty"`
	Attrs    map[string]string `json:"attrs,omitempty"`
	Styles   map[string]string `json:"styles,omitempty"`
	Rect     string            `json:"rect,omitempty"`
	Covered  bool              `json:"covered_by_another_element,omitempty"`
	Disabled bool              `json:"disabled,omitempty"`
	HTML     string            `json:"html,omitempty"`
}

type Snapshot struct {
	URL      string         `json:"url"`
	Title    string         `json:"title,omitempty"`
	Ready    bool           `json:"ready"`
	Blank    bool           `json:"blank"`
	Text     string         `json:"text,omitempty"`
	Elements []Element      `json:"elements,omitempty"`
	Errors   []RuntimeError `json:"errors,omitempty"`
	Failed   []Request      `json:"failed_requests,omitempty"`
	Requests []Request      `json:"requests,omitempty"` // ALL calls (success+fail), rich

	Logs     []LogLine         `json:"logs,omitempty"`
	Viewport string            `json:"viewport,omitempty"`
	ScrollY  int               `json:"sy,omitempty"`
	Layout   *Layout           `json:"layout,omitempty"`
	Storage  map[string]string `json:"storage,omitempty"`
	Detail   *Detail           `json:"detail,omitempty"`
	At       time.Time         `json:"at"`
}

type Command struct {
	ID        string         `json:"id"`
	Do        string         `json:"do"`
	Ref       string         `json:"ref,omitempty"`
	Text      string         `json:"text,omitempty"`
	Key       string         `json:"key,omitempty"`
	URL       string         `json:"url,omitempty"`
	TextMatch string         `json:"text_match,omitempty"`
	Role      string         `json:"role,omitempty"`
	Timeout   int            `json:"timeout,omitempty"`
	Extra     map[string]any `json:"extra,omitempty"`
	X         int            `json:"x,omitempty"`
	Y         int            `json:"y,omitempty"`
	X2        int            `json:"x2,omitempty"`
	Y2        int            `json:"y2,omitempty"`
	ToRef     string         `json:"to_ref,omitempty"`
	ToMatch   string         `json:"to_match,omitempty"`
}

type state struct {
	snap     Snapshot
	errors   []RuntimeError
	queue    []Command
	waiters  map[string]chan Snapshot
	lastSeen time.Time
	lastSent string
	wake     chan struct{}
}

func NewStore() *Store { return &Store{sessions: map[key]*state{}} }

func (s *Store) at(k key) *state {
	st, ok := s.sessions[k]
	if !ok {
		st = &state{waiters: map[string]chan Snapshot{}, wake: make(chan struct{})}
		s.sessions[k] = st
	}
	return st
}

func (s *Store) Report(app, session string, snap Snapshot, reloaded bool) {
	if app == "" || session == "" {
		return
	}
	k := key{app, session}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.at(k)
	st.lastSeen = time.Now()
	snap.At = st.lastSeen
	incoming := snap.Errors
	snap.Errors = nil
	st.snap = snap
	for _, e := range incoming {
		st.appendError(e)
	}
	if !reloaded || len(st.waiters) == 0 {
		return
	}
	out := st.snap
	out.Errors = append([]RuntimeError(nil), st.errors...)
	for id, ch := range st.waiters {
		delete(st.waiters, id)
		select {
		case ch <- out:
		default:
		}
	}
	st.queue = nil
}

func (st *state) appendError(e RuntimeError) {
	for i := range st.errors {
		if st.errors[i].Kind == e.Kind && st.errors[i].Message == e.Message && st.errors[i].Line == e.Line {
			st.errors[i].Count++
			return
		}
	}
	e.Count = 1
	st.errors = append(st.errors, e)
	if len(st.errors) > maxErrors {
		st.errors = st.errors[len(st.errors)-maxErrors:]
	}
}

func (s *Store) Observe(app, session string) (Snapshot, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.sessions[key{app, session}]
	if !ok || st.lastSeen.IsZero() {
		return Snapshot{}, false
	}
	out := st.snap
	out.Errors = append([]RuntimeError(nil), st.errors...)
	return out, true
}

func (s *Store) Live(app, session string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.sessions[key{app, session}]
	return ok && !st.lastSeen.IsZero() && time.Since(st.lastSeen) < staleAfter
}

func (s *Store) ClearErrors(app, session string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st, ok := s.sessions[key{app, session}]; ok {
		st.errors = nil
	}
}

func (s *Store) Submit(ctx context.Context, app, session string, cmd Command) (Snapshot, error) {
	k := key{app, session}
	ch := make(chan Snapshot, 1)

	s.mu.Lock()
	st := s.at(k)
	if !st.lastSeen.IsZero() && time.Since(st.lastSeen) > staleAfter {
		s.mu.Unlock()
		return Snapshot{}, ErrNoPreview
	}
	if len(st.queue) >= maxQueued {
		s.mu.Unlock()
		return Snapshot{}, ErrBusy
	}
	st.queue = append(st.queue, cmd)
	st.waiters[cmd.ID] = ch
	st.ring()
	s.mu.Unlock()

	timer := time.NewTimer(commandTimeout)
	defer timer.Stop()
	select {
	case snap := <-ch:
		return snap, nil
	case <-ctx.Done():
		s.drop(k, cmd.ID)
		return Snapshot{}, ctx.Err()
	case <-timer.C:
		s.drop(k, cmd.ID)
		return Snapshot{}, ErrNoPreview
	}
}

func (st *state) ring() {
	if st.wake != nil {
		close(st.wake)
	}
	st.wake = make(chan struct{})
}

func (s *Store) Wait(ctx context.Context, app, session string, budget time.Duration) []Command {
	s.mu.Lock()
	st := s.at(key{app, session})
	st.lastSeen = time.Now()
	if len(st.queue) > 0 {
		out := st.queue
		st.queue = nil
		s.mu.Unlock()
		return out
	}
	wake := st.wake
	s.mu.Unlock()

	timer := time.NewTimer(budget)
	defer timer.Stop()
	select {
	case <-wake:
		return s.Take(app, session)
	case <-ctx.Done():
		return nil
	case <-timer.C:
		return nil
	}
}

func (s *Store) drop(k key, id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st, ok := s.sessions[k]; ok {
		delete(st.waiters, id)
		for i, c := range st.queue {
			if c.ID == id {
				st.queue = append(st.queue[:i], st.queue[i+1:]...)
				break
			}
		}
	}
}

func (s *Store) Take(app, session string) []Command {
	if app == "" || session == "" {
		return nil
	}
	k := key{app, session}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.at(k)
	st.lastSeen = time.Now()
	if len(st.queue) == 0 {
		return nil
	}
	out := st.queue
	st.queue = nil
	return out
}

func (s *Store) Complete(app, session, id string, snap Snapshot) {
	k := key{app, session}
	s.mu.Lock()
	st, ok := s.sessions[k]
	if !ok {
		s.mu.Unlock()
		return
	}
	st.lastSeen = time.Now()
	snap.At = st.lastSeen
	incoming := snap.Errors
	snap.Errors = nil
	st.snap = snap
	for _, e := range incoming {
		st.appendError(e)
	}
	ch, waiting := st.waiters[id]
	if waiting {
		delete(st.waiters, id)
	}
	out := st.snap
	out.Errors = append([]RuntimeError(nil), st.errors...)
	s.mu.Unlock()

	if waiting {
		select {
		case ch <- out:
		default:
		}
	}
}

func (s *Store) SwapSent(app, session, fingerprint string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.at(key{app, session})
	prev := st.lastSent
	st.lastSent = fingerprint
	return prev
}

func (s *Store) Forget(app, session string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, key{app, session})
}
