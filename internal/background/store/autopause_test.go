package store

import (
	"context"
	"testing"
	"time"
)

func TestConsecutiveFailures_CountsTheCurrentStreakOnly(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	base := time.Date(2026, 9, 26, 10, 0, 0, 0, time.UTC)
	for i, outcome := range []string{"failed", "ok", "failed", "retrying", "failed", "failed"} {
		if err := s.RecordRun(ctx, Run{JobID: "j", AppID: "app", TriggerID: "t1", Outcome: outcome, StartedAt: base.Add(time.Duration(i) * time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := s.ConsecutiveFailures(ctx, "t1", 5); err != nil || n != 3 {
		t.Fatalf("three failures since the last success, a retry does not count, got %d %v", n, err)
	}
	if n, _ := s.ConsecutiveFailures(ctx, "t1", 2); n != 2 {
		t.Fatalf("the count stops at the requested limit, got %d", n)
	}
	if n, _ := s.ConsecutiveFailures(ctx, "unknown", 5); n != 0 {
		t.Fatalf("a trigger without runs has no streak, got %d", n)
	}
}

func TestExpiredTestTriggers_OnlyOldArmedTestTriggers(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	old := time.Now().Add(-2 * time.Hour)
	for _, tr := range []Trigger{
		{ID: "old-test", AppID: "a", Provider: "p", Adapter: "cron", Enabled: true, TestOnly: true, UpdatedAt: old, CreatedAt: old},
		{ID: "fresh-test", AppID: "a", Provider: "p", Adapter: "cron", Enabled: true, TestOnly: true},
		{ID: "old-real", AppID: "a", Provider: "p", Adapter: "cron", Enabled: true, UpdatedAt: old, CreatedAt: old},
		{ID: "old-off", AppID: "a", Provider: "p", Adapter: "cron", Enabled: false, TestOnly: true, UpdatedAt: old, CreatedAt: old},
	} {
		if err := s.db.Create(&tr).Error; err != nil {
			t.Fatal(err)
		}
		if !tr.UpdatedAt.IsZero() {
			s.db.Model(&Trigger{}).Where("id = ?", tr.ID).UpdateColumn("updated_at", tr.UpdatedAt)
		}
	}
	got, err := s.ExpiredTestTriggers(ctx, time.Now().Add(-time.Hour))
	if err != nil || len(got) != 1 || got[0].ID != "old-test" {
		t.Fatalf("only a test trigger armed for over an hour expires, got %v %v", got, err)
	}
}
