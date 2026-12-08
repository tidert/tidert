package server

import (
	"sync"
	"time"
)

// A message a channel hands over twice (WhatsApp sending again what it could not read at first, a webhook
// retried) enters its conversation once. Memory stays flat whatever the traffic: an id is forgotten after
// inboundOnceFor, and past inboundOnceMax the oldest go first.
const (
	inboundOnceFor = 10 * time.Minute
	inboundOnceMax = 50_000
)

type onceEntry struct {
	key string
	at  time.Time
}

type inboundOnce struct {
	mu    sync.Mutex
	seen  map[string]time.Time
	queue []onceEntry
	head  int
	ttl   time.Duration
	max   int
}

func newInboundOnce(ttl time.Duration, max int) *inboundOnce {
	return &inboundOnce{seen: map[string]time.Time{}, ttl: ttl, max: max}
}

var inboundSeen = newInboundOnce(inboundOnceFor, inboundOnceMax)

// claim says whether this message is new; a copy of one claimed a moment ago is refused.
func (o *inboundOnce) claim(key string, now time.Time) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	for o.head < len(o.queue) && (len(o.queue)-o.head >= o.max || now.Sub(o.queue[o.head].at) >= o.ttl) {
		e := o.queue[o.head]
		if at, ok := o.seen[e.key]; ok && at.Equal(e.at) {
			delete(o.seen, e.key)
		}
		o.queue[o.head] = onceEntry{}
		o.head++
	}
	if o.head > 1024 && o.head*2 > len(o.queue) {
		o.queue = append(make([]onceEntry, 0, len(o.queue)-o.head), o.queue[o.head:]...)
		o.head = 0
	}
	if at, ok := o.seen[key]; ok && now.Sub(at) < o.ttl {
		return false
	}
	o.seen[key] = now
	o.queue = append(o.queue, onceEntry{key: key, at: now})
	return true
}

// release forgets a message that never reached its conversation, so its next copy is taken.
func (o *inboundOnce) release(key string) {
	o.mu.Lock()
	delete(o.seen, key)
	o.mu.Unlock()
}

func (o *inboundOnce) size() (int, int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.seen), len(o.queue) - o.head
}
