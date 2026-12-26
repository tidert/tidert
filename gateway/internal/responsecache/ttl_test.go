package responsecache

import (
	"testing"
	"time"
)

func TestTTL_AShorterLifetimeAppliesToAnswersAlreadyCached(t *testing.T) {
	t.Cleanup(func() { ttlSeconds.Store(DefaultTTL) })
	c := NewCache()
	c.Set("k", "answer")
	c.mu.Lock()
	e := c.entries["k"]
	e.storedAt = time.Now().Add(-time.Minute)
	c.entries["k"] = e
	c.mu.Unlock()
	if _, ok := c.Get("k"); !ok {
		t.Fatal("a one-minute-old answer is served with the default five-minute lifetime")
	}
	ttlSeconds.Store(30)
	if _, ok := c.Get("k"); ok {
		t.Fatal("a one-minute-old answer is still served with a 30 s lifetime")
	}
}

func TestTTL_TheLifetimeIsAWholeNumberOfSecondsInRange(t *testing.T) {
	for v, want := range map[string]bool{"10": true, "86400": true, "300": true, "9": false, "86401": false, "30.5": false, `"60"`: false, "true": false} {
		if _, ok := parseTTL([]byte(v)); ok != want {
			t.Fatalf("parseTTL(%s) = %v, want %v", v, ok, want)
		}
	}
}
