package responsecache

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tidert/tidert/gateway/internal/runtimesettings"
)

const localMaxEntries = 5000

type entry struct {
	payload  any
	servedBy string
	storedAt time.Time
	era      uint64
}

const (
	EnabledKey = "cache_enabled"
	TTLKey     = "cache_default_ttl_seconds"
	DefaultTTL = 300
	minTTL     = 10
	maxTTL     = 86400
)

var (
	enabled    atomic.Bool
	ttlSeconds atomic.Int64
	era        atomic.Uint64
)

func init() {
	enabled.Store(true)
	ttlSeconds.Store(DefaultTTL)
	runtimesettings.Register(runtimesettings.Setting{
		Key: EnabledKey,
		Spec: map[string]any{"key": EnabledKey, "group": "cache", "kind": "bool",
			"label":       "Response cache",
			"description": "Answers an identical call again from memory: same caller, same body, temperature 0, no tools, not streamed. Off = no lookup at all.",
			"implemented": true},
		Default: true,
		Check: func(v []byte) string {
			var b bool
			if json.Unmarshal(v, &b) != nil {
				return EnabledKey + " must be true or false"
			}
			return ""
		},
		Apply: func(v []byte) {
			var b bool
			if json.Unmarshal(v, &b) == nil && enabled.Swap(b) && !b {
				era.Add(1)
			}
		},
	})
	runtimesettings.Register(runtimesettings.Setting{
		Key: TTLKey,
		Spec: map[string]any{"key": TTLKey, "group": "cache", "kind": "int",
			"label": "Cache lifetime (s)", "min": minTTL, "max": maxTTL,
			"description": "How long a cached answer is served. A shorter lifetime also applies to answers already cached.",
			"implemented": true},
		Default: DefaultTTL,
		Check: func(v []byte) string {
			if _, ok := parseTTL(v); !ok {
				return fmt.Sprintf("%s must be a whole number of seconds between %d and %d", TTLKey, minTTL, maxTTL)
			}
			return ""
		},
		Apply: func(v []byte) {
			if n, ok := parseTTL(v); ok {
				ttlSeconds.Store(n)
			}
		},
	})
}

func parseTTL(v []byte) (int64, bool) {
	var f float64
	if json.Unmarshal(v, &f) != nil || f != float64(int64(f)) || f < minTTL || f > maxTTL {
		return 0, false
	}
	return int64(f), true
}

func ttl() time.Duration { return time.Duration(ttlSeconds.Load()) * time.Second }

// Cache uses an RWMutex so the chat hot path (which only reads) doesn't
// serialise behind unrelated cache writes. Get is by far the dominant op
// on a warm gateway, so blocking concurrent reads on a sync.Mutex turned
// the response-cache into a global throughput choke point under load.
type Cache struct {
	mu      sync.RWMutex
	entries map[string]entry
	order   []string
}

func NewCache() *Cache {
	return &Cache{entries: make(map[string]entry, localMaxEntries)}
}

func (c *Cache) On() bool { return c != nil && enabled.Load() }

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
	if !c.On() {
		return nil, "", false
	}
	c.mu.RLock()
	e, ok := c.entries[key]
	c.mu.RUnlock()
	if !ok {
		return nil, "", false
	}
	if e.era != era.Load() || time.Since(e.storedAt) >= ttl() {
		c.mu.Lock()
		if cur, ok := c.entries[key]; ok && cur.storedAt == e.storedAt {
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
	if !c.On() {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[key] = entry{payload: payload, servedBy: servedBy, storedAt: time.Now(), era: era.Load()}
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
