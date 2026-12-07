package cron

import (
	"testing"
	"time"
)

// The catch-up path passed a UTC time while the firing loop passed a local one.
// Whatever zone the caller hands over, the slot must be the same.
func TestCatchUpAgreesWithFiringWhateverZoneTheCallerUses(t *testing.T) {
	s, err := ParseIn("0 9 * * *", "Asia/Tokyo")
	if err != nil {
		t.Fatal(err)
	}
	from := time.Date(2026, 8, 15, 3, 0, 0, 0, time.UTC)
	viaUTC := s.Next(from.UTC())
	viaLocal := s.Next(from.Local())
	viaTokyo := s.Next(from.In(time.FixedZone("probe", 9*3600)))
	if !viaUTC.Equal(viaLocal) || !viaUTC.Equal(viaTokyo) {
		t.Fatalf("the same schedule must give the same instant: %s / %s / %s", viaUTC, viaLocal, viaTokyo)
	}
	if viaUTC.In(mustLoad(t, "Asia/Tokyo")).Hour() != 9 {
		t.Fatalf("and it must be 09:00 in Tokyo, got %s", viaUTC)
	}
}

// An unzoned schedule must keep behaving exactly as it did for installed apps.
func TestAnExistingAppWithoutAZoneIsUntouched(t *testing.T) {
	s, err := Parse("0 9 * * 1-5")
	if err != nil {
		t.Fatal(err)
	}
	next := s.Next(time.Date(2026, 8, 15, 3, 0, 0, 0, time.UTC))
	if next.Hour() != 9 {
		t.Fatalf("must still fire at 09:00 server time, got %s", next)
	}
	if wd := next.Weekday(); wd == time.Saturday || wd == time.Sunday {
		t.Fatalf("must still skip the weekend, got %s", wd)
	}
}

// The dedup key must not move when a zone is added, or a restart re-fires slots.
func TestTheDedupSlotStaysAnAbsoluteInstant(t *testing.T) {
	tokyo, _ := ParseIn("0 9 * * *", "Asia/Tokyo")
	from := time.Date(2026, 8, 15, 3, 0, 0, 0, time.UTC)
	slot := tokyo.Next(from).UTC().Format("2006-01-02T15:04")
	if slot != tokyo.Next(from.Local()).UTC().Format("2006-01-02T15:04") {
		t.Fatal("the dedup slot must not depend on the caller's zone, or a restart fires twice")
	}
}

func mustLoad(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}
