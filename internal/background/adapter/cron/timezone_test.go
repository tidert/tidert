package cron

import (
	"testing"
	"time"
)

func TestNineAmMeansNineAmWhereTheUserLives(t *testing.T) {
	douala, err := ParseIn("0 9 * * *", "Africa/Douala")
	if err != nil {
		t.Fatal(err)
	}
	tokyo, err := ParseIn("0 9 * * *", "Asia/Tokyo")
	if err != nil {
		t.Fatal(err)
	}
	from := time.Date(2026, 8, 15, 0, 0, 0, 0, time.UTC)

	d := douala.Next(from)
	if d.Hour() != 9 || d.Minute() != 0 {
		t.Fatalf("the user asked for 09:00 in Douala, got %s", d)
	}
	if d.UTC().Hour() != 8 {
		t.Fatalf("Douala is UTC+1: 09:00 there is 08:00 UTC, got %s", d.UTC())
	}

	k := tokyo.Next(from)
	if k.Hour() != 9 {
		t.Fatalf("the user asked for 09:00 in Tokyo, got %s", k)
	}
	if k.UTC().Hour() != 0 {
		t.Fatalf("Tokyo is UTC+9: 09:00 there is 00:00 UTC, got %s", k.UTC())
	}
	if d.Equal(k) {
		t.Fatal("two zones asking for 09:00 must fire at two different instants")
	}
}

func TestSummerTimeDoesNotDriftTheHour(t *testing.T) {
	paris, err := ParseIn("0 9 * * *", "Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	winter := paris.Next(time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC))
	summer := paris.Next(time.Date(2026, 7, 10, 0, 0, 0, 0, time.UTC))

	if winter.Hour() != 9 || summer.Hour() != 9 {
		t.Fatalf("09:00 must stay 09:00 across DST, got %s and %s", winter, summer)
	}
	if winter.UTC().Hour() == summer.UTC().Hour() {
		t.Fatal("Paris shifts by an hour in summer: the UTC instant must move, or the schedule is drifting")
	}
}

func TestAnHourThatDoesNotExistIsSkippedNotStalled(t *testing.T) {
	// Europe/Paris jumps 02:00 -> 03:00 on 2026-03-29: 02:30 never happens.
	s, err := ParseIn("30 2 * * *", "Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	next := s.Next(time.Date(2026, 3, 28, 12, 0, 0, 0, time.UTC))
	if next.IsZero() {
		t.Fatal("a schedule must still fire around a DST jump")
	}
	if next.Day() != 28 && next.Day() != 29 && next.Day() != 30 {
		t.Fatalf("the run must land on a nearby day, got %s", next)
	}
}

func TestNoZoneKeepsTheOldBehaviour(t *testing.T) {
	s, err := Parse("0 9 * * *")
	if err != nil {
		t.Fatal(err)
	}
	if s.Zone() != time.Local.String() {
		t.Fatalf("a schedule with no zone must stay on the server clock, got %q", s.Zone())
	}
	got := s.Next(time.Now())
	if got.Hour() != 9 {
		t.Fatalf("an existing app must keep firing at 09:00 server time, got %s", got)
	}
}

func TestAnUnknownZoneIsRefusedLoudly(t *testing.T) {
	if _, err := ParseIn("0 9 * * *", "Mars/Olympus"); err == nil {
		t.Fatal("a zone nobody can resolve must fail at arming, not fire at a random hour")
	}
	if _, err := ParseIn("0 9 * * *", ""); err != nil {
		t.Fatalf("an empty zone is not an error, it means the server clock: %v", err)
	}
}

func TestZoneIsReportedSoTheFormCanShowIt(t *testing.T) {
	s, _ := ParseIn("0 9 * * *", "Africa/Douala")
	if s.Zone() != "Africa/Douala" {
		t.Fatalf("the schedule must name its own zone, got %q", s.Zone())
	}
}
