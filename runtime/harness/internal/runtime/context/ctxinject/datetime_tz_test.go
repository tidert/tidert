package ctxinject

import (
	"strings"
	"testing"
	"time"
)

func TestDatetime_TheAgentReadsItsUsersClock(t *testing.T) {
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Skip("no tz database")
	}
	utc := time.Date(2026, 9, 30, 6, 30, 0, 0, time.UTC)
	got := biDatetime(Data{Now: utc.In(paris)})
	if !strings.Contains(got, "local time 08:30") || !strings.Contains(got, "Europe/Paris") || !strings.Contains(got, "UTC+02:00") {
		t.Fatalf("06:30 UTC reads as 08:30 in Paris, zone named: %s", got)
	}
}
