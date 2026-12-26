package live

import (
	"sync"
	"sync/atomic"
	"time"
)

type Call struct {
	SessionID string
	UserID    string
	AppID     string
	AgentID   string
	Model     string
	Stream    bool
	Started   time.Time
}

const shardCount = 64

type shard struct {
	mu    sync.Mutex
	calls map[uint64]Call
	_     [40]byte
}

type Registry struct {
	seq    atomic.Uint64
	open   atomic.Int64
	shards [shardCount]shard
}

func NewRegistry() *Registry {
	r := &Registry{}
	for i := range r.shards {
		r.shards[i].calls = make(map[uint64]Call)
	}
	return r
}

func (r *Registry) Begin(c Call) uint64 {
	if r == nil {
		return 0
	}
	id := r.seq.Add(1)
	if c.Started.IsZero() {
		c.Started = time.Now()
	}
	s := &r.shards[id%shardCount]
	s.mu.Lock()
	s.calls[id] = c
	s.mu.Unlock()
	r.open.Add(1)
	return id
}

func (r *Registry) End(id uint64) {
	if r == nil || id == 0 {
		return
	}
	s := &r.shards[id%shardCount]
	s.mu.Lock()
	_, ok := s.calls[id]
	delete(s.calls, id)
	s.mu.Unlock()
	if ok {
		r.open.Add(-1)
	}
}

func (r *Registry) Open() int64 {
	if r == nil {
		return 0
	}
	return r.open.Load()
}

func (r *Registry) Visit(fn func(Call)) {
	if r == nil {
		return
	}
	for i := range r.shards {
		s := &r.shards[i]
		s.mu.Lock()
		for _, c := range s.calls {
			fn(c)
		}
		s.mu.Unlock()
	}
}
