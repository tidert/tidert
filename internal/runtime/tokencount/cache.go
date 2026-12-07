package tokencount

import (
	"crypto/sha256"
	"sync"
)

const defaultCacheMaxEntries = 1 << 20

type countCache struct {
	mu  sync.RWMutex
	m   map[[32]byte]int
	max int
}

func newCountCache(max int) *countCache {
	return &countCache{m: make(map[[32]byte]int), max: max}
}

func cacheKey(family, text string) [32]byte {
	h := sha256.New()
	_, _ = h.Write([]byte(family))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(text))
	var k [32]byte
	copy(k[:], h.Sum(nil))
	return k
}

func (c *countCache) get(family, text string) (int, bool) {
	k := cacheKey(family, text)
	c.mu.RLock()
	n, ok := c.m[k]
	c.mu.RUnlock()
	return n, ok
}

func (c *countCache) put(family, text string, n int) {
	k := cacheKey(family, text)
	c.mu.Lock()
	if len(c.m) < c.max {
		c.m[k] = n
	}
	c.mu.Unlock()
}

func (c *countCache) size() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.m)
}
