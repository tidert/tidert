package live

import (
	"math"
	"sort"
	"strings"
	"time"
)

const (
	StatSeconds    = statSeconds
	WorkingSeconds = ringSeconds
	partSessions   = 200
)

type RunningSession struct {
	SessionID string    `json:"session_id"`
	UserID    string    `json:"user_id"`
	AppID     string    `json:"app_id"`
	Model     string    `json:"model"`
	Calls     int64     `json:"calls"`
	Since     time.Time `json:"since"`
}

type PartSession struct {
	SessionID string    `json:"session_id"`
	UserID    string    `json:"user_id"`
	AppID     string    `json:"app_id"`
	Model     string    `json:"model"`
	Calls     int64     `json:"calls"`
	Agents    int64     `json:"agents"`
	Tokens    int64     `json:"tokens"`
	CostUSD   float64   `json:"cost_usd"`
	Errors    int64     `json:"errors"`
	First     time.Time `json:"first_call_at"`
	Last      time.Time `json:"last_call_at"`
}

type PartStats struct {
	Requests  int64          `json:"requests"`
	Errors    int64          `json:"errors"`
	Tokens    int64          `json:"tokens"`
	CostUSD   float64        `json:"cost_usd"`
	CacheHits int64          `json:"cache_hits"`
	Failover  int64          `json:"failover"`
	LatSum    float64        `json:"lat_sum"`
	LatN      int64          `json:"lat_n"`
	Hist      map[int]uint32 `json:"hist,omitempty"`
	LastEvent *time.Time     `json:"last_event_at,omitempty"`
}

type Part struct {
	Instance        string           `json:"instance"`
	At              time.Time        `json:"at"`
	Stats           PartStats        `json:"stats"`
	Sessions        []PartSession    `json:"sessions"`
	SessionsTotal   int              `json:"sessions_total"`
	SessionsCapped  bool             `json:"sessions_capped"`
	Running         []RunningSession `json:"running"`
	RunningCalls    int64            `json:"running_calls"`
	RunningSessions int              `json:"running_sessions"`
}

func toPartStats(s Stats) PartStats {
	p := PartStats{Requests: s.Requests, Errors: s.Errors, Tokens: s.Tokens, CostUSD: s.CostUSD, CacheHits: s.CacheHits, Failover: s.Failover, LatSum: s.LatSum, LatN: s.LatN}
	for i, n := range s.Hist {
		if n > 0 {
			if p.Hist == nil {
				p.Hist = make(map[int]uint32)
			}
			p.Hist[i] = n
		}
	}
	if !s.LastEvent.IsZero() {
		t := s.LastEvent
		p.LastEvent = &t
	}
	return p
}

func (p PartStats) stats() Stats {
	s := Stats{Requests: p.Requests, Errors: p.Errors, Tokens: p.Tokens, CostUSD: p.CostUSD, CacheHits: p.CacheHits, Failover: p.Failover, LatSum: p.LatSum, LatN: p.LatN}
	for i, n := range p.Hist {
		if i >= 0 && i < histBuckets {
			s.Hist[i] += n
		}
	}
	if p.LastEvent != nil {
		s.LastEvent = *p.LastEvent
	}
	return s
}

func BuildPart(instance string, now time.Time, reg *Registry, win *Window, limit int) Part {
	p := Part{Instance: instance, At: now.UTC()}
	p.Stats = toPartStats(win.Stats(now, statSeconds))
	sessions, capped := win.Sessions(now, ringSeconds)
	p.SessionsTotal, p.SessionsCapped = len(sessions), capped
	sort.Slice(sessions, func(i, j int) bool { return sessions[i].Last.After(sessions[j].Last) })
	if limit > 0 && len(sessions) > limit {
		sessions = sessions[:limit]
	}
	p.Sessions = make([]PartSession, 0, len(sessions))
	for _, s := range sessions {
		p.Sessions = append(p.Sessions, PartSession{SessionID: s.ID, UserID: s.UserID, AppID: s.AppID, Model: s.Model, Calls: s.Calls, Agents: s.Agents, Tokens: s.Tokens, CostUSD: s.CostUSD, Errors: s.Errors, First: s.First.UTC(), Last: s.Last.UTC()})
	}
	running := map[string]*RunningSession{}
	reg.Visit(func(c Call) {
		p.RunningCalls++
		root, _, sub := strings.Cut(c.SessionID, "::")
		if root == "" {
			return
		}
		r := running[root]
		if r == nil {
			r = &RunningSession{SessionID: root, Since: c.Started}
			running[root] = r
		}
		if !sub || r.UserID == "" {
			if c.UserID != "" {
				r.UserID = c.UserID
			}
			if c.AppID != "" {
				r.AppID = c.AppID
			}
			if c.Model != "" {
				r.Model = c.Model
			}
		}
		r.Calls++
		if c.Started.Before(r.Since) {
			r.Since = c.Started
		}
	})
	p.RunningSessions = len(running)
	p.Running = make([]RunningSession, 0, len(running))
	for _, r := range running {
		r.Since = r.Since.UTC()
		p.Running = append(p.Running, *r)
	}
	sort.Slice(p.Running, func(i, j int) bool { return p.Running[i].Since.Before(p.Running[j].Since) })
	if limit > 0 && len(p.Running) > limit {
		p.Running = p.Running[:limit]
	}
	return p
}

type ViewStats struct {
	Seconds    int        `json:"window_seconds"`
	Requests   int64      `json:"requests"`
	RPS        float64    `json:"rps"`
	Errors     int64      `json:"errors"`
	Tokens     int64      `json:"tokens_total"`
	CostUSD    float64    `json:"cost_usd"`
	CacheHits  int64      `json:"cache_hits"`
	Failover   int64      `json:"failover_requests"`
	AvgMS      *float64   `json:"avg_latency_ms"`
	P50MS      *float64   `json:"p50_latency_ms"`
	P95MS      *float64   `json:"p95_latency_ms"`
	P99MS      *float64   `json:"p99_latency_ms"`
	LastEvent  *time.Time `json:"last_event_at"`
	RunningNow int64      `json:"running_calls"`
}

type ViewSession struct {
	PartSession
	Running      int64      `json:"running"`
	RunningSince *time.Time `json:"running_since,omitempty"`
}

type ViewWorking struct {
	Seconds int           `json:"window_seconds"`
	Total   int           `json:"total"`
	Exact   bool          `json:"exact"`
	Items   []ViewSession `json:"sessions"`
}

type View struct {
	Instances int         `json:"instances"`
	Stats     ViewStats   `json:"stats"`
	Working   ViewWorking `json:"working"`
}

func round(v float64, d int) float64 {
	p := math.Pow(10, float64(d))
	return math.Round(v*p) / p
}

func Merge(parts []Part, limit int) View {
	v := View{Instances: len(parts)}
	var st Stats
	exact := true
	byID := map[string]*ViewSession{}
	unlisted := 0
	for _, p := range parts {
		ps := p.Stats.stats()
		st.Merge(&ps)
		v.Stats.RunningNow += p.RunningCalls
		if p.SessionsCapped {
			exact = false
		}
		if p.SessionsTotal > len(p.Sessions) {
			unlisted += p.SessionsTotal - len(p.Sessions)
			if len(parts) > 1 {
				exact = false
			}
		}
		for _, s := range p.Sessions {
			cur := byID[s.SessionID]
			if cur == nil {
				byID[s.SessionID] = &ViewSession{PartSession: s}
				continue
			}
			cur.Calls += s.Calls
			cur.Tokens += s.Tokens
			cur.CostUSD += s.CostUSD
			cur.Errors += s.Errors
			if s.Agents > cur.Agents {
				cur.Agents = s.Agents
			}
			if s.First.Before(cur.First) {
				cur.First = s.First
			}
			if s.Last.After(cur.Last) {
				cur.Last = s.Last
				if s.Model != "" {
					cur.Model = s.Model
				}
			}
			if cur.UserID == "" {
				cur.UserID = s.UserID
			}
			if cur.AppID == "" {
				cur.AppID = s.AppID
			}
		}
		if p.RunningSessions > len(p.Running) {
			unlisted += p.RunningSessions - len(p.Running)
			exact = false
		}
		for _, r := range p.Running {
			cur := byID[r.SessionID]
			if cur == nil {
				cur = &ViewSession{PartSession: PartSession{SessionID: r.SessionID, UserID: r.UserID, AppID: r.AppID, Model: r.Model, Agents: 1}}
				byID[r.SessionID] = cur
			}
			cur.Running += r.Calls
			since := r.Since
			if cur.RunningSince == nil || since.Before(*cur.RunningSince) {
				cur.RunningSince = &since
			}
			if cur.UserID == "" {
				cur.UserID = r.UserID
			}
			if cur.AppID == "" {
				cur.AppID = r.AppID
			}
			if cur.Model == "" {
				cur.Model = r.Model
			}
		}
	}
	listedTotal := len(byID)
	v.Stats.Seconds = statSeconds
	v.Stats.Requests = st.Requests
	v.Stats.RPS = round(float64(st.Requests)/float64(statSeconds), 2)
	v.Stats.Errors = st.Errors
	v.Stats.Tokens = st.Tokens
	v.Stats.CostUSD = round(st.CostUSD, 6)
	v.Stats.CacheHits = st.CacheHits
	v.Stats.Failover = st.Failover
	if a, ok := st.Average(); ok {
		a = round(a, 2)
		v.Stats.AvgMS = &a
	}
	for _, q := range []struct {
		q   float64
		dst **float64
	}{{0.5, &v.Stats.P50MS}, {0.95, &v.Stats.P95MS}, {0.99, &v.Stats.P99MS}} {
		if x, ok := st.Percentile(q.q); ok {
			x = round(x, 2)
			*q.dst = &x
		}
	}
	if !st.LastEvent.IsZero() {
		t := st.LastEvent
		v.Stats.LastEvent = &t
	}
	items := make([]ViewSession, 0, len(byID))
	for _, s := range byID {
		items = append(items, *s)
	}
	sort.Slice(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if (a.Running > 0) != (b.Running > 0) {
			return a.Running > 0
		}
		if a.Running > 0 {
			return a.RunningSince.Before(*b.RunningSince)
		}
		return a.Last.After(b.Last)
	})
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	v.Working = ViewWorking{Seconds: ringSeconds, Total: listedTotal + unlisted, Exact: exact, Items: items}
	return v
}
