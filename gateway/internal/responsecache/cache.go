package responsecache

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sync"
	"time"
)

const localMaxEntries = 5000

type entry struct {
	payload   any
	servedBy  string // provider slug that originally served this response
	expiresAt time.Time
}

// Cache uses an RWMutex so the chat hot path (which only reads) doesn't
// serialise behind unrelated cache writes. Get is by far the dominant op
// on a warm gateway, so blocking concurrent reads on a sync.Mutex turned
// the response-cache into a global throughput choke point under load.
type Cache struct {
	mu      sync.RWMutex
	entries map[string]entry
	order   []string
	maxAge  time.Duration
}

func NewCache(maxAge time.Duration) *Cache {
	if maxAge <= 0 {
		maxAge = 5 * time.Minute
	}
	return &Cache{
		entries: make(map[string]entry, localMaxEntries),
		maxAge:  maxAge,
	}
}

func (c *Cache) Get(key string) (any, bool) {
	payload, _, ok := c.GetWithMeta(key)
	return payload, ok
}

// GetWithMeta returns the cached payload, the provider slug that
// originally served it ("served_by"), and a hit flag. recordCacheHit
// uses servedBy to tag usage_events.served_by — without it, analytics
// can't tell which provider produced the cached response and
// dashboards show empty served_by attribution for every cache hit.
func (c *Cache) GetWithMeta(key string) (any, string, bool) {
	c.mu.RLock()
	e, ok := c.entries[key]
	c.mu.RUnlock()
	if !ok {
		return nil, "", false
	}
	if time.Now().After(e.expiresAt) {
		c.mu.Lock()
		if cur, ok := c.entries[key]; ok && cur.expiresAt == e.expiresAt {
			delete(c.entries, key)
		}
		c.mu.Unlock()
		return nil, "", false
	}
	return e.payload, e.servedBy, true
}

func (c *Cache) Set(key string, payload any) {
	c.SetWithMeta(key, payload, "")
}

// SetWithMeta stores a payload alongside the served_by attribution. The
// dispatcher MUST pass the provider slug it just used so cache hits can
// preserve that information in usage_events.
func (c *Cache) SetWithMeta(key string, payload any, servedBy string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[key] = entry{payload: payload, servedBy: servedBy, expiresAt: time.Now().Add(c.maxAge)}
	c.order = append(c.order, key)
	if len(c.order) > localMaxEntries {
		old := c.order[0]
		c.order = c.order[1:]
		delete(c.entries, old)
	}
}

// Clear drops every cached entry. Called when plan-level config that
// the cache key cannot encode (e.g. allowed_categories array contents)
// changes — without this, a user whose plan just got locked could keep
// hitting cached responses for the previously-allowed model.
func (c *Cache) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = make(map[string]entry, localMaxEntries)
	c.order = nil
}

func IsCacheable(body map[string]any) bool {
	if body == nil {
		return false
	}
	if streaming, ok := body["stream"].(bool); ok && streaming {
		return false
	}
	if t, ok := body["temperature"].(float64); !ok || t != 0 {
		return false
	}
	if _, ok := body["tools"]; ok {
		if v, _ := body["tools"].([]any); len(v) > 0 {
			return false
		}
	}
	if _, ok := body["tool_choice"]; ok {
		return false
	}
	if _, ok := body["functions"]; ok {
		return false
	}
	if _, ok := body["function_call"]; ok {
		return false
	}
	if n, ok := body["n"].(float64); ok && n > 1 {
		return false
	}
	if _, ok := body["messages"]; !ok {
		return false
	}
	if _, ok := body["model"]; !ok {
		return false
	}
	return true
}

func ComputeKey(userID string, body map[string]any) string {
	if !IsCacheable(body) {
		return ""
	}
	canon := make(map[string]any, len(body))
	for k, v := range body {
		if k != "stream" && k != "stream_options" {
			canon[k] = v
		}
	}
	payload, err := json.Marshal(canon)
	if err != nil {
		return ""
	}
	h := sha256.Sum256(payload)
	return "v2:resp:" + userID + ":" + hex.EncodeToString(h[:])
}
