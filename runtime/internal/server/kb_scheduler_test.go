package server

import (
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/platform/config"
)

func TestNormalizeSchedule(t *testing.T) {
	cases := map[string]string{
		"daily": "daily", "WEEKLY": "weekly", "Monthly": "monthly",
		"off": "", "": "", "hourly": "", "garbage": "",
	}
	for in, want := range cases {
		if got := normalizeSchedule(in); got != want {
			t.Errorf("normalizeSchedule(%q)=%q want %q", in, got, want)
		}
	}
}

func TestNextRunFrom(t *testing.T) {
	base := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	if got := nextRunFrom("off", base); !got.IsZero() {
		t.Error("off should be zero time")
	}
	if got := nextRunFrom("daily", base); !got.Equal(base.Add(24 * time.Hour)) {
		t.Errorf("daily wrong: %v", got)
	}
	if got := nextRunFrom("weekly", base); !got.Equal(base.Add(7 * 24 * time.Hour)) {
		t.Errorf("weekly wrong: %v", got)
	}
}

// The background quota resolver: a scheduled crawl gets its plan's caps from the
// stored plan string alone (no request), and free is the safe floor for unknown.
func TestKBQuotaForPlan(t *testing.T) {
	d := &Daemon{cfg: &config.Config{Quotas: testQuotas()}}
	if q := d.kbQuotaForPlan("admin"); q != kbQuotaUnlimited {
		t.Error("admin should be unlimited")
	}
	if q := d.kbQuotaForPlan("self-host"); q != kbQuotaUnlimited {
		t.Error("self-host should be unlimited")
	}
	if q := d.kbQuotaForPlan("pro"); q != kbQuotaOf(testQuotas().Plans["pro"]) {
		t.Error("pro should map to pro quota")
	}
	if q := d.kbQuotaForPlan("garbage"); q != kbQuotaOf(testQuotas().Plans["free"]) {
		t.Error("unknown plan must fold to free (safe floor), never unlimited")
	}
	if q := d.kbQuotaForPlan(""); q != kbQuotaOf(testQuotas().Plans["free"]) {
		t.Error("empty plan must fold to free")
	}
}
