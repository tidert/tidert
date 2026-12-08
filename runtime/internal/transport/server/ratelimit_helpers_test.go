package server

import (
	"testing"
	"time"
)

// freshRateLimits empties the public form limiter before a test and after it,
// so no test is refused because an earlier one used up a limit.
func freshRateLimits(t *testing.T) {
	reset := func() {
		publicFormLimiter.mu.Lock()
		publicFormLimiter.hits = map[string][]time.Time{}
		publicFormLimiter.mu.Unlock()
	}
	reset()
	t.Cleanup(reset)
}
