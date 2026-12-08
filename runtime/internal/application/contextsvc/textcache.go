package contextsvc

import (
	"crypto/sha256"
	"encoding/binary"
	"sync"
)

// textCache remembers what a piece of text costs in one vocabulary.
//
// System sections and tool schemas repeat: identical across every session of
// an app, and identical between two turns of the same session unless something
// changed. Counting them once instead of once per session is the difference
// between tokenising a system prompt a million times and tokenising it once.
//
// Keyed by content, so a dynamic prompt is handled without special cases: the
// section that changed misses, the sections that did not, hit.
//
// Memory is bounded by two generations. When the live generation fills, it
// becomes the old one and a fresh one starts; the old one still answers reads
// until it is dropped in turn. Nothing is evicted one entry at a time, so a
// lookup never waits on bookkeeping.
type textCache struct {
	mu   sync.RWMutex
	cur  map[[32]byte]int
	prev map[[32]byte]int
	cap  int
}

func newTextCache(capacity int) *textCache {
	if capacity <= 0 {
		capacity = 4096
	}
	return &textCache{cur: make(map[[32]byte]int, 64), cap: capacity}
}

func cacheKey(text, provider, model string) [32]byte {
	h := sha256.New()
	h.Write([]byte(provider))
	h.Write([]byte{0})
	h.Write([]byte(model))
	h.Write([]byte{0})
	var n [8]byte
	binary.LittleEndian.PutUint64(n[:], uint64(len(text)))
	h.Write(n[:])
	h.Write([]byte(text))
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

func (c *textCache) get(k [32]byte) (int, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if v, ok := c.cur[k]; ok {
		return v, true
	}
	v, ok := c.prev[k]
	return v, ok
}

func (c *textCache) put(k [32]byte, tokens int) {
	if tokens <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.cur) >= c.cap {
		c.prev = c.cur
		c.cur = make(map[[32]byte]int, 64)
	}
	c.cur[k] = tokens
}
