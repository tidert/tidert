package quota

import (
	"context"
	"testing"
	"time"
)

// concurrent_sessions enforcement is DORMANT at the gate (concurrencyEnforced =
// false) after it wrongly blocked ordinary multi-tab users. These tests cover
// the underlying admitConcurrency MECHANISM directly, so it stays correct for
// when the feature is redesigned and re-enabled — without depending on the
// master switch (which keeps CheckWithOverage from ever blocking on it today).

func ptrInt(n int) *int { return &n }

func TestAdmitConcurrency_BlocksNewSessionOverCap(t *testing.T) {
	e := syncTestEngine(&Definition{ConcurrentSessions: ptrInt(2)})
	now := time.Now().UTC()
	if b := e.admitConcurrency("u1", "s1", 2, now); b != nil {
		t.Fatalf("s1 must be admitted, got %+v", b)
	}
	if b := e.admitConcurrency("u1", "s2", 2, now); b != nil {
		t.Fatalf("s2 must be admitted, got %+v", b)
	}
	b := e.admitConcurrency("u1", "s3", 2, now)
	if b == nil || b.Metric != "concurrent_sessions" {
		t.Fatalf("s3 must be refused with a concurrency block, got %+v", b)
	}
	// Never a sticky block — concurrency is transient.
	if e.CheckBlock("u1") != nil {
		t.Fatal("concurrency must not set a sticky block")
	}
}

func TestAdmitConcurrency_ActiveSessionNeverCutOff(t *testing.T) {
	e := syncTestEngine(&Definition{ConcurrentSessions: ptrInt(1)})
	now := time.Now().UTC()
	if b := e.admitConcurrency("u1", "s1", 1, now); b != nil {
		t.Fatal("s1 must be admitted")
	}
	for i := 0; i < 5; i++ {
		if b := e.admitConcurrency("u1", "s1", 1, now); b != nil {
			t.Fatalf("active session s1 must never be cut off, got %+v", b)
		}
	}
	if b := e.admitConcurrency("u1", "s2", 1, now); b == nil {
		t.Fatal("s2 must be refused while s1 holds the only slot")
	}
}

func TestAdmitConcurrency_PruneFreesSlot(t *testing.T) {
	e := syncTestEngine(&Definition{ConcurrentSessions: ptrInt(1)})
	now := time.Now().UTC()
	if b := e.admitConcurrency("u1", "s1", 1, now); b != nil {
		t.Fatal("s1 admitted")
	}
	e.mu.Lock()
	e.shard("u1").sessions["u1"]["s1"] = e.shard("u1").sessions["u1"]["s1"].Add(-2 * concurrencyWindow)
	e.mu.Unlock()
	e.pruneSessions(time.Now().UTC())
	if b := e.admitConcurrency("u1", "s2", 1, now); b != nil {
		t.Fatalf("slot should have freed after prune, got %+v", b)
	}
}

// The gate must NEVER block on concurrency while the feature is dormant, even
// when the plan sets a positive cap and sessions are reused — the wallet/plan
// checks proceed as if concurrency didn't exist.
func TestConcurrency_DormantAtGate(t *testing.T) {
	if concurrencyEnforced {
		t.Skip("concurrency enforcement is on; this guards the dormant contract")
	}
	e := syncTestEngine(&Definition{ConcurrentSessions: ptrInt(1)})
	ctx := WithSessionID(context.Background(), "s-any")
	for i := 0; i < 5; i++ {
		if b, _ := e.CheckWithOverage(ctx, "u1"); b != nil {
			t.Fatalf("dormant concurrency must never block at the gate, got %+v", b)
		}
	}
}
