package live

import (
	"hash/maphash"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type Done struct {
	At        time.Time
	SessionID string
	UserID    string
	AppID     string
	Model     string
	Tokens    int64
	CostUSD   float64
	Error     bool
	CacheHit  bool
	Failover  bool
	LatencyMS float64
}

const (
	ringSeconds    = 300
	statSeconds    = 60
	histBuckets    = 490
	histBase       = 0.01
	histGrowth     = 1.04
	windowShards   = 16
	maxSessions    = 8192
	maxSubSessions = 64
)

var logGrowth = math.Log(histGrowth)

func histIndex(ms float64) int {
	if ms <= histBase {
		return 0
	}
	i := int(math.Log(ms/histBase) / logGrowth)
	if i >= histBuckets {
		return histBuckets - 1
	}
	return i
}

func histValue(i int) float64 {
	return histBase * math.Pow(histGrowth, float64(i)+0.5)
}

type second struct {
	sec      int64
	requests int64
	errors   int64
	tokens   int64
	cost     float64
	cacheHit int64
	failover int64
	latSum   float64
	latN     int64
	hist     *[histBuckets]uint32
}

type Session struct {
	ID       string
	UserID   string
	AppID    string
	Model    string
	Calls    int64
	Tokens   int64
	CostUSD  float64
	Errors   int64
	First    time.Time
	Last     time.Time
	Agents   int64
	subs     map[string]struct{}
	rootSeen bool
}

type windowShard struct {
	mu       sync.Mutex
	ring     [ringSeconds]second
	sessions map[string]*Session
	dropped  int64
}

type Window struct {
	seed   maphash.Seed
	shards [windowShards]windowShard
	last   atomic.Int64
}

func NewWindow() *Window {
	w := &Window{seed: maphash.MakeSeed()}
	for i := range w.shards {
		w.shards[i].sessions = make(map[string]*Session)
	}
	return w
}

func rootOf(sid string) (string, string, bool) {
	root, _, sub := strings.Cut(sid, "::")
	return root, sid, sub
}

func (w *Window) Add(d Done) {
	if w == nil {
		return
	}
	if d.At.IsZero() {
		d.At = time.Now()
	}
	root, full, sub := rootOf(d.SessionID)
	key := root
	if key == "" {
		key = d.UserID
	}
	sh := &w.shards[maphash.String(w.seed, key)%windowShards]
	sec := d.At.Unix()
	sh.mu.Lock()
	b := &sh.ring[sec%ringSeconds]
	if b.sec != sec {
		h := b.hist
		*b = second{sec: sec, hist: h}
		if h != nil {
			*h = [histBuckets]uint32{}
		}
	}
	b.requests++
	b.tokens += d.Tokens
	b.cost += d.CostUSD
	if d.Error {
		b.errors++
	}
	if d.CacheHit {
		b.cacheHit++
	}
	if d.Failover {
		b.failover++
	}
	if d.LatencyMS > 0 {
		if b.hist == nil {
			b.hist = new([histBuckets]uint32)
		}
		b.hist[histIndex(d.LatencyMS)]++
		b.latSum += d.LatencyMS
		b.latN++
	}
	if root != "" {
		s := sh.sessions[root]
		if s == nil {
			if len(sh.sessions) >= maxSessions/windowShards {
				sh.evictLocked(d.At.Add(-ringSeconds * time.Second))
			}
			if len(sh.sessions) < maxSessions/windowShards {
				s = &Session{ID: root, First: d.At, Last: d.At}
				sh.sessions[root] = s
			} else {
				sh.dropped++
			}
		}
		if s != nil {
			if !sub || !s.rootSeen {
				if d.UserID != "" {
					s.UserID = d.UserID
				}
				if d.AppID != "" {
					s.AppID = d.AppID
				}
				if d.Model != "" {
					s.Model = d.Model
				}
			}
			if !sub {
				s.rootSeen = true
			} else if len(s.subs) < maxSubSessions {
				if s.subs == nil {
					s.subs = make(map[string]struct{})
				}
				s.subs[full] = struct{}{}
			}
			s.Calls++
			s.Tokens += d.Tokens
			s.CostUSD += d.CostUSD
			if d.Error {
				s.Errors++
			}
			if d.At.Before(s.First) {
				s.First = d.At
			}
			if d.At.After(s.Last) {
				s.Last = d.At
			}
		}
	}
	sh.mu.Unlock()
	ns := d.At.UnixNano()
	for {
		cur := w.last.Load()
		if ns <= cur || w.last.CompareAndSwap(cur, ns) {
			break
		}
	}
}

func (sh *windowShard) evictLocked(before time.Time) {
	for k, s := range sh.sessions {
		if s.Last.Before(before) {
			delete(sh.sessions, k)
		}
	}
}

type Stats struct {
	Seconds   int
	Requests  int64
	Errors    int64
	Tokens    int64
	CostUSD   float64
	CacheHits int64
	Failover  int64
	LatSum    float64
	LatN      int64
	Hist      [histBuckets]uint32
	LastEvent time.Time
}

func (s *Stats) Merge(o *Stats) {
	s.Requests += o.Requests
	s.Errors += o.Errors
	s.Tokens += o.Tokens
	s.CostUSD += o.CostUSD
	s.CacheHits += o.CacheHits
	s.Failover += o.Failover
	s.LatSum += o.LatSum
	s.LatN += o.LatN
	for i, n := range o.Hist {
		s.Hist[i] += n
	}
	if o.LastEvent.After(s.LastEvent) {
		s.LastEvent = o.LastEvent
	}
}

func (s *Stats) Percentile(q float64) (float64, bool) {
	var total uint64
	for _, n := range s.Hist {
		total += uint64(n)
	}
	if total == 0 {
		return 0, false
	}
	rank := uint64(math.Ceil(q * float64(total)))
	if rank < 1 {
		rank = 1
	}
	var seen uint64
	for i, n := range s.Hist {
		seen += uint64(n)
		if seen >= rank {
			return histValue(i), true
		}
	}
	return histValue(histBuckets - 1), true
}

func (s *Stats) Average() (float64, bool) {
	if s.LatN == 0 {
		return 0, false
	}
	return s.LatSum / float64(s.LatN), true
}

func (w *Window) Stats(now time.Time, seconds int) Stats {
	out := Stats{Seconds: seconds}
	if w == nil {
		return out
	}
	if seconds > ringSeconds {
		seconds = ringSeconds
	}
	from := now.Unix() - int64(seconds)
	for i := range w.shards {
		sh := &w.shards[i]
		sh.mu.Lock()
		for j := range sh.ring {
			b := &sh.ring[j]
			if b.sec <= from || b.sec > now.Unix() || b.requests == 0 {
				continue
			}
			out.Requests += b.requests
			out.Errors += b.errors
			out.Tokens += b.tokens
			out.CostUSD += b.cost
			out.CacheHits += b.cacheHit
			out.Failover += b.failover
			out.LatSum += b.latSum
			out.LatN += b.latN
			if b.hist != nil {
				for k, n := range b.hist {
					out.Hist[k] += n
				}
			}
		}
		sh.mu.Unlock()
	}
	if ns := w.last.Load(); ns > 0 {
		out.LastEvent = time.Unix(0, ns).UTC()
	}
	return out
}

func (w *Window) Sessions(now time.Time, seconds int) ([]Session, bool) {
	if w == nil {
		return nil, false
	}
	since := now.Add(-time.Duration(seconds) * time.Second)
	var out []Session
	capped := false
	for i := range w.shards {
		sh := &w.shards[i]
		sh.mu.Lock()
		sh.evictLocked(now.Add(-ringSeconds * time.Second))
		if sh.dropped > 0 {
			capped = true
		}
		for _, s := range sh.sessions {
			if s.Last.Before(since) {
				continue
			}
			c := *s
			c.subs = nil
			c.Agents = 1 + int64(len(s.subs))
			out = append(out, c)
		}
		sh.mu.Unlock()
	}
	return out, capped
}
