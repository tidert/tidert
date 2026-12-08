package server

import (
	"testing"
	"time"
)

func TestLastUsedOf_IsTheMostRecentActivityAcrossSessions(t *testing.T) {
	if !lastUsedOf(nil).IsZero() {
		t.Fatal("no session means never used")
	}
	got := lastUsedOf([]sessionSummary{
		{StartedAt: "2026-09-20T10:00:00Z", UpdatedAt: "2026-09-21T09:00:00.5Z"},
		{StartedAt: "2026-09-28T08:00:00Z"},
		{UpdatedAt: "not a date"},
	})
	want := time.Date(2026, 9, 28, 8, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("last used = %v, want %v", got, want)
	}
}
