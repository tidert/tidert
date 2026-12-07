package globalcost

import (
	"testing"
	"time"
)

func TestTracker_DisabledWhenCapZero(t *testing.T) {
	tr := New(0, PeriodMonthly, nil)
	tr.Record(100.0)
	ok, _, _ := tr.Allow()
	if !ok {
		t.Fatal("disabled tracker must always Allow")
	}
}

func TestTracker_BlocksAtCap(t *testing.T) {
	tr := New(10.0, PeriodMonthly, nil)
	ok, spent, cap := tr.Allow()
	if !ok || spent != 0 || cap != 10 {
		t.Fatalf("initial Allow wrong: ok=%v spent=%v cap=%v", ok, spent, cap)
	}
	tr.Record(5)
	if ok, _, _ := tr.Allow(); !ok {
		t.Fatal("half-spent must still Allow")
	}
	tr.Record(5.1)
	if ok, spent, _ := tr.Allow(); ok {
		t.Fatalf("at/over cap must block, got Allow with spent=%v", spent)
	}
}

func TestTracker_DailyRollover(t *testing.T) {
	tr := New(10.0, PeriodDaily, nil)
	tr.Record(15)
	if ok, _, _ := tr.Allow(); ok {
		t.Fatal("must be blocked before rollover")
	}
	// Simulate next day by rewinding periodStart.
	tr.periodStart.Store(time.Now().UTC().AddDate(0, 0, -2).Unix())
	tr.rolloverIfNeeded(time.Now().UTC())
	if got := tr.Spent(); got != 0 {
		t.Fatalf("after rollover Spent must reset to 0, got %v", got)
	}
	if ok, _, _ := tr.Allow(); !ok {
		t.Fatal("after rollover Allow must return true again")
	}
}

func TestTracker_NegativeRecordIgnored(t *testing.T) {
	tr := New(10.0, PeriodMonthly, nil)
	tr.Record(-5)
	if got := tr.Spent(); got != 0 {
		t.Fatalf("negative Record must be ignored, got %v", got)
	}
}

func TestTracker_NilSafe(t *testing.T) {
	var tr *Tracker
	tr.Record(100)
	ok, spent, cap := tr.Allow()
	if !ok || spent != 0 || cap != 0 {
		t.Fatalf("nil tracker must Allow with zeroes, got ok=%v spent=%v cap=%v", ok, spent, cap)
	}
}

func TestPeriodStart(t *testing.T) {
	tNow := time.Date(2026, 5, 15, 14, 23, 7, 0, time.UTC)
	if got := periodStart(tNow, PeriodDaily); got.Day() != 15 || got.Hour() != 0 {
		t.Fatalf("daily periodStart wrong: %v", got)
	}
	if got := periodStart(tNow, PeriodMonthly); got.Day() != 1 || got.Month() != 5 {
		t.Fatalf("monthly periodStart wrong: %v", got)
	}
}
