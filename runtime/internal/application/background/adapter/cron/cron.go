package cron

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/background/adapter"
	"github.com/tidert/tidert/runtime/internal/platform/safego"
)

type Schedule struct {
	min, hour, dom, month, dow map[int]bool
	domStar, dowStar           bool
	loc                        *time.Location
	expr                       string
}

type fieldDef struct {
	lo, hi int
}

var fields = []fieldDef{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 6}}

func Parse(expr string) (*Schedule, error) {
	parts := strings.Fields(expr)
	if len(parts) != 5 {
		return nil, fmt.Errorf("cron: expected 5 fields, got %d in %q", len(parts), expr)
	}
	sets := make([]map[int]bool, 5)
	for i, p := range parts {
		s, err := parseField(p, fields[i].lo, fields[i].hi)
		if err != nil {
			return nil, fmt.Errorf("cron: field %d (%q): %w", i, p, err)
		}
		sets[i] = s
	}
	if sets[4][7] {
		sets[4][0] = true
		delete(sets[4], 7)
	}
	return &Schedule{
		min: sets[0], hour: sets[1], dom: sets[2], month: sets[3], dow: sets[4],
		domStar: parts[2] == "*", dowStar: parts[4] == "*",
		loc:  time.Local,
		expr: strings.Join(parts, " "),
	}, nil
}

func (s *Schedule) String() string {
	if s == nil {
		return ""
	}
	return s.expr + " (" + s.Zone() + ")"
}

func ParseIn(expr, zone string) (*Schedule, error) {
	s, err := Parse(expr)
	if err != nil {
		return nil, err
	}
	loc, err := LoadZone(zone)
	if err != nil {
		return nil, err
	}
	s.loc = loc
	return s, nil
}

func LoadZone(zone string) (*time.Location, error) {
	z := strings.TrimSpace(zone)
	if z == "" {
		return time.Local, nil
	}
	loc, err := time.LoadLocation(z)
	if err != nil {
		return nil, fmt.Errorf("cron: unknown timezone %q", z)
	}
	return loc, nil
}

func (s *Schedule) Zone() string {
	if s == nil || s.loc == nil {
		return time.Local.String()
	}
	return s.loc.String()
}

func parseField(f string, lo, hi int) (map[int]bool, error) {
	out := map[int]bool{}
	for _, part := range strings.Split(f, ",") {
		step := 1
		rng := part
		if i := strings.IndexByte(part, '/'); i >= 0 {
			s, err := strconv.Atoi(part[i+1:])
			if err != nil || s < 1 {
				return nil, fmt.Errorf("bad step %q", part)
			}
			step = s
			rng = part[:i]
		}
		var start, end int
		switch {
		case rng == "*":
			start, end = lo, hi
		case strings.IndexByte(rng, '-') >= 0:
			ab := strings.SplitN(rng, "-", 2)
			a, err1 := strconv.Atoi(ab[0])
			b, err2 := strconv.Atoi(ab[1])
			if err1 != nil || err2 != nil {
				return nil, fmt.Errorf("bad range %q", rng)
			}
			start, end = a, b
		default:
			v, err := strconv.Atoi(rng)
			if err != nil {
				return nil, fmt.Errorf("bad value %q", rng)
			}
			start, end = v, v
		}
		if start < lo || end > hi || start > end {
			return nil, fmt.Errorf("out of range %d-%d (allowed %d-%d)", start, end, lo, hi)
		}
		for v := start; v <= end; v += step {
			out[v] = true
		}
	}
	return out, nil
}

func (s *Schedule) Next(after time.Time) time.Time {
	loc := s.loc
	if loc == nil {
		loc = time.Local
	}
	t := after.In(loc).Truncate(time.Minute).Add(time.Minute)
	limit := t.AddDate(4, 0, 0)
	for ; t.Before(limit); t = t.Add(time.Minute) {
		if s.matches(t.In(loc)) {
			return t.In(loc)
		}
	}
	return time.Time{}
}

func (s *Schedule) matches(t time.Time) bool {
	if !s.min[t.Minute()] || !s.hour[t.Hour()] || !s.month[int(t.Month())] {
		return false
	}
	domOK := s.dom[t.Day()]
	dowOK := s.dow[int(t.Weekday())]

	if !s.domStar && !s.dowStar {
		return domOK || dowOK
	}
	return domOK && dowOK
}

type Provider struct {
	AppID    string
	Name     string
	Schedule *Schedule

	CatchUpFrom time.Time
}

type Adapter struct {
	mu        sync.Mutex
	providers []Provider
	armed     map[string]context.CancelFunc
	now       func() time.Time
	ctx       context.Context
	sink      adapter.Sink
}

const maxCatchUpScan = 2000

func New(providers []Provider) *Adapter {
	return &Adapter{providers: providers, armed: map[string]context.CancelFunc{}, now: time.Now}
}

func (a *Adapter) Name() string { return "cron" }

func (a *Adapter) Send(context.Context, map[string]any, string) error { return nil }

func (a *Adapter) Start(ctx context.Context, sink adapter.Sink) error {
	a.mu.Lock()
	a.ctx, a.sink = ctx, sink
	for _, p := range a.providers {
		if _, ok := a.armed[p.Name]; !ok {
			pctx, cancel := context.WithCancel(ctx)
			a.armed[p.Name] = cancel
			safego.Go("cron.run", func() { a.run(pctx, p, sink) })
		}
	}
	a.mu.Unlock()
	<-ctx.Done()
	return nil
}

func (a *Adapter) Arm(p Provider) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	replaced := false
	for i := range a.providers {
		if a.providers[i].Name == p.Name {
			a.providers[i] = p
			replaced = true
			break
		}
	}
	if !replaced {
		a.providers = append(a.providers, p)
	}
	if a.ctx == nil {
		return false
	}
	if _, ok := a.armed[p.Name]; ok {
		return false
	}
	pctx, cancel := context.WithCancel(a.ctx)
	a.armed[p.Name] = cancel
	safego.Go("cron.run", func() { a.run(pctx, p, a.sink) })
	return true
}

func (a *Adapter) Disarm(name string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	cancel, ok := a.armed[name]
	if !ok {
		return false
	}
	cancel()
	delete(a.armed, name)
	for i := range a.providers {
		if a.providers[i].Name == name {
			a.providers = append(a.providers[:i], a.providers[i+1:]...)
			break
		}
	}
	return true
}

func (a *Adapter) missedSlot(p Provider) string {
	if p.CatchUpFrom.IsZero() {
		return ""
	}
	now := a.now().UTC()
	last := time.Time{}
	t := p.CatchUpFrom.UTC()
	for i := 0; i < maxCatchUpScan; i++ {
		next := p.Schedule.Next(t)
		if next.IsZero() || next.After(now) {
			break
		}
		last = next
		t = next
	}
	if last.IsZero() {
		return ""
	}
	return last.UTC().Format("2006-01-02T15:04")
}

// fireCount is local to this run() invocation - one goroutine owns one
// armed provider exclusively (Arm always cancels+replaces before spawning a
// new run()), so a plain counter needs no lock. It resets to 0 on every
// (re)arm, including a restart of the service - it's a dev-facing "how many
// times has this run since it went live" counter, not a durable audit trail
// (see Kind=="schedule"/store.Run rows for that).
func (a *Adapter) run(ctx context.Context, p Provider, sink adapter.Sink) {
	fireCount := 0
	if slot := a.missedSlot(p); slot != "" {
		fireCount++
		fireEvent(ctx, sink, adapter.Event{
			AppID: p.AppID, Provider: p.Name, Adapter: "cron", DedupKey: p.Name + ":" + slot,
			Source: "cron", Payload: map[string]any{
				"scheduled_for": slot, "catch_up": true, "timezone": p.Schedule.Zone(),
				"fire_count": fireCount, "app_id": p.AppID,
			},
		})
	}
	for {
		next := p.Schedule.Next(a.now())
		if next.IsZero() {
			return
		}
		wait := time.Until(next)
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		fire := next.UTC().Format("2006-01-02T15:04")
		fireCount++
		fireEvent(ctx, sink, adapter.Event{
			AppID:    p.AppID,
			Provider: p.Name,
			Adapter:  "cron",
			DedupKey: p.Name + ":" + fire,
			Source:   "cron",
			Payload: map[string]any{
				"scheduled_for":       fire,
				"scheduled_for_local": next.Format("2006-01-02T15:04"),
				"timezone":            p.Schedule.Zone(),
				"fire_count":          fireCount,
				"app_id":              p.AppID,
			},
		})
	}
}

func fireEvent(ctx context.Context, sink adapter.Sink, ev adapter.Event) {
	defer safego.Recover("cron.fire")
	_ = sink(ctx, ev)
}
