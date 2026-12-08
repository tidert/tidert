package cron

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/background/adapter"
)

func mustParse(t *testing.T, e string) *Schedule {
	t.Helper()
	s, err := Parse(e)
	if err != nil {
		t.Fatalf("Parse(%q): %v", e, err)
	}
	return s
}

func TestParse_Rejects(t *testing.T) {
	for _, bad := range []string{"", "* * * *", "60 * * * *", "* 24 * * *", "*/0 * * * *", "5-2 * * * *", "a * * * *"} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("Parse(%q) should fail", bad)
		}
	}
}

func TestNext_EveryMinute(t *testing.T) {
	s := mustParse(t, "* * * * *")
	at := time.Date(2026, 1, 2, 3, 4, 30, 0, time.UTC)
	if got := s.Next(at); !got.Equal(time.Date(2026, 1, 2, 3, 5, 0, 0, time.UTC)) {
		t.Fatalf("next = %v", got)
	}
}

func TestNext_SpecificTime(t *testing.T) {

	s, err := ParseIn("0 9 * * 1-5", "UTC")
	if err != nil {
		t.Fatal(err)
	}

	at := time.Date(2026, 1, 3, 10, 0, 0, 0, time.UTC)
	got := s.Next(at)
	want := time.Date(2026, 1, 5, 9, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("next = %v, want %v", got, want)
	}
}

func TestNext_StepAndList(t *testing.T) {
	s := mustParse(t, "*/15 * * * *")
	at := time.Date(2026, 1, 1, 0, 7, 0, 0, time.UTC)
	if got := s.Next(at); got.Minute() != 15 {
		t.Fatalf("next minute = %d, want 15", got.Minute())
	}
	s2 := mustParse(t, "5,35 * * * *")
	at2 := time.Date(2026, 1, 1, 0, 10, 0, 0, time.UTC)
	if got := s2.Next(at2); got.Minute() != 35 {
		t.Fatalf("next minute = %d, want 35", got.Minute())
	}
}

func TestNext_VixieDayOr(t *testing.T) {

	s := mustParse(t, "0 0 15 * 1")

	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	got := s.Next(at)
	if got.Day() != 5 {
		t.Fatalf("vixie-or next day = %d, want 5 (first Monday)", got.Day())
	}
}

func TestAdapter_Fires(t *testing.T) {
	s := mustParse(t, "* * * * *")
	a := New([]Provider{{Name: "tick", Schedule: s}})

	a.now = func() time.Time { return time.Date(2020, 1, 1, 0, 0, 30, 0, time.UTC) }

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := make(chan adapter.Event, 1)
	sink := func(c context.Context, ev adapter.Event) error {
		select {
		case ch <- ev:
		case <-c.Done():
		}
		return nil
	}
	go func() { _ = a.Start(ctx, sink) }()

	select {
	case ev := <-ch:
		if ev.Provider != "tick" || ev.Adapter != "cron" || ev.DedupKey == "" {
			t.Fatalf("bad event: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cron did not fire")
	}
	cancel()
}

func TestAdapter_RuntimeArmFires(t *testing.T) {
	s := mustParse(t, "* * * * *")
	a := New(nil)
	a.now = func() time.Time { return time.Date(2020, 1, 1, 0, 0, 30, 0, time.UTC) }

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := make(chan adapter.Event, 1)
	sink := func(c context.Context, ev adapter.Event) error {
		select {
		case ch <- ev:
		case <-c.Done():
		}
		return nil
	}
	go func() { _ = a.Start(ctx, sink) }()

	deadline := time.After(2 * time.Second)
	for {
		a.Arm(Provider{Name: "rt", Schedule: s})
		select {
		case ev := <-ch:
			if ev.Provider != "rt" {
				t.Fatalf("wrong provider fired: %+v", ev)
			}
			cancel()
			return
		case <-time.After(5 * time.Millisecond):
		case <-deadline:
			t.Fatal("runtime-armed cron never fired")
		}
	}
}

func TestAdapter_ArmIdempotent(t *testing.T) {
	s := mustParse(t, "* * * * *")
	a := New(nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = a.Start(ctx, func(context.Context, adapter.Event) error { return nil }) }()

	isArmed := func() bool { a.mu.Lock(); defer a.mu.Unlock(); _, ok := a.armed["dup"]; return ok }
	deadline := time.After(2 * time.Second)
	for !isArmed() {
		a.Arm(Provider{Name: "dup", Schedule: s})
		select {
		case <-time.After(2 * time.Millisecond):
		case <-deadline:
			t.Fatal("dup was never armed")
		}
	}
	if a.Arm(Provider{Name: "dup", Schedule: s}) {
		t.Fatal("re-arming an already-armed name must not launch a second goroutine")
	}
}

func TestAdapter_DisarmStopsFiring(t *testing.T) {
	s := mustParse(t, "* * * * *")
	a := New(nil)
	var fires int64
	sink := func(context.Context, adapter.Event) error { atomic.AddInt64(&fires, 1); return nil }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = a.Start(ctx, sink) }()

	deadline := time.After(2 * time.Second)
	for {
		a.Arm(Provider{Name: "d", Schedule: s})
		a.mu.Lock()
		_, ok := a.armed["d"]
		a.mu.Unlock()
		if ok {
			break
		}
		select {
		case <-time.After(2 * time.Millisecond):
		case <-deadline:
			t.Fatal("never armed")
		}
	}
	if !a.Disarm("d") {
		t.Fatal("Disarm returned false for an armed provider")
	}
	a.mu.Lock()
	_, stillArmed := a.armed["d"]
	a.mu.Unlock()
	if stillArmed {
		t.Fatal("provider still armed after Disarm")
	}
	if a.Disarm("d") {
		t.Fatal("second Disarm should return false")
	}
}

func TestAdapter_CatchUpFiresMissedSlot(t *testing.T) {
	s := mustParse(t, "* * * * *")

	now := time.Date(2026, 7, 5, 10, 30, 0, 0, time.UTC)
	a := New(nil)
	a.now = func() time.Time { return now }

	got := a.missedSlot(Provider{Name: "c", Schedule: s, CatchUpFrom: now.Add(-3 * time.Minute)})
	if got != "2026-07-05T10:30" {
		t.Errorf("missedSlot = %q, want 2026-07-05T10:30 (latest slot <= now, not covered by the normal loop)", got)
	}

	if s := a.missedSlot(Provider{Name: "c", Schedule: mustParse(t, "* * * * *")}); s != "" {
		t.Errorf("no CatchUpFrom → missedSlot = %q, want empty", s)
	}
}
