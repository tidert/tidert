package turn

import (
	"context"
	"testing"
	"time"
)

func capsOf(t *testing.T, cfg PoolConfig, appID string, want int) {
	t.Helper()
	p := NewPool(cfg)
	if got := p.effectiveAppCap(appID); got != want {
		t.Errorf("effectiveAppCap(%q) = %d, want %d", appID, got, want)
	}
}

func TestAppCap_TightensButNeverExceedsOperator(t *testing.T) {
	own := func(m map[string]int) func(string) int {
		return func(appID string) int { return m[appID] }
	}

	capsOf(t, PoolConfig{PerAppCap: 256, AppCap: own(map[string]int{"a": 4})}, "a", 4)
	capsOf(t, PoolConfig{PerAppCap: 256, AppCap: own(map[string]int{"a": 1000})}, "a", 256)
	capsOf(t, PoolConfig{PerAppCap: 256, AppCap: own(map[string]int{})}, "a", 256)
	capsOf(t, PoolConfig{PerAppCap: 0, AppCap: own(map[string]int{"a": 4})}, "a", 4)
	capsOf(t, PoolConfig{PerAppCap: 256}, "a", 256)
	capsOf(t, PoolConfig{PerAppCap: 256, AppCap: own(map[string]int{"a": 256})}, "a", 256)
}

func TestAppCap_IsEnforcedOnAcquire(t *testing.T) {
	p := NewPool(PoolConfig{
		PerAppCap: 256,
		AppCap:    func(string) int { return 2 },
	})
	ctx := context.Background()

	t1, err := p.Acquire(ctx, "demo", "alice")
	if err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	t2, err := p.Acquire(ctx, "demo", "bob")
	if err != nil {
		t.Fatalf("second acquire: %v", err)
	}

	tight, cancel := context.WithTimeout(ctx, 80*time.Millisecond)
	defer cancel()
	if _, err := p.Acquire(tight, "demo", "carol"); err == nil {
		t.Fatal("third acquire must block: the app caps itself at 2")
	}

	t1.Release()
	if t3, err := p.Acquire(ctx, "demo", "carol"); err != nil {
		t.Fatalf("a slot freed up, acquire must succeed: %v", err)
	} else {
		t3.Release()
	}
	t2.Release()
}

func TestAppCap_DoesNotLeakAcrossApps(t *testing.T) {
	p := NewPool(PoolConfig{
		PerAppCap: 256,
		AppCap:    func(appID string) int { return map[string]int{"tight": 1}[appID] },
	})
	ctx := context.Background()

	held, err := p.Acquire(ctx, "tight", "alice")
	if err != nil {
		t.Fatalf("acquire tight: %v", err)
	}
	defer held.Release()

	other, err := p.Acquire(ctx, "roomy", "alice")
	if err != nil {
		t.Fatalf("a capped app must not throttle a different app: %v", err)
	}
	other.Release()
}
