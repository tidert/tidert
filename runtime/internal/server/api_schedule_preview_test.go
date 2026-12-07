package server

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPreviewFiresInTheZoneTheUserPicked(t *testing.T) {
	_, out := previewSchedule(t, `{"schedule":"0 9 * * *","timezone":"Asia/Tokyo"}`)
	if out["ok"] != true {
		t.Fatalf("a real IANA zone must be accepted: %v", out)
	}
	if out["timezone"] != "Asia/Tokyo" {
		t.Fatalf("the preview must echo the zone it computed in, got %v", out["timezone"])
	}
	runs, _ := out["next"].([]any)
	at, err := time.Parse(time.RFC3339, runs[0].(string))
	if err != nil {
		t.Fatal(err)
	}
	if at.In(mustZone(t, "Asia/Tokyo")).Hour() != 9 {
		t.Fatalf("09:00 in Tokyo must be 09:00 in Tokyo, got %s", at)
	}
}

func TestPreviewRefusesAZoneNobodyCanResolve(t *testing.T) {
	code, out := previewSchedule(t, `{"schedule":"0 9 * * *","timezone":"Mars/Olympus"}`)
	if code != 200 {
		t.Fatalf("a zone still being typed is not a server error, got %d", code)
	}
	if out["ok"] != false || out["error"] == "" {
		t.Fatalf("an unresolvable zone must be named, not silently ignored: %v", out)
	}
}

func mustZone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func previewSchedule(t *testing.T, body string) (int, map[string]any) {
	t.Helper()
	d := &Daemon{}
	rec := httptest.NewRecorder()
	d.previewSchedule(rec, httptest.NewRequest("POST", "/api/automations/schedule/preview", strings.NewReader(body)))
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestPreviewSaysWhenTheNextRunsAre(t *testing.T) {
	code, out := previewSchedule(t, `{"schedule":"0 9 * * 1-5"}`)
	if code != 200 || out["ok"] != true {
		t.Fatalf("a valid weekday schedule must preview: %d %v", code, out)
	}
	runs, _ := out["next"].([]any)
	if len(runs) != 5 {
		t.Fatalf("the form shows several runs so the user can recognise the rhythm, got %d", len(runs))
	}
	var prev time.Time
	for i, r := range runs {
		at, err := time.Parse(time.RFC3339, r.(string))
		if err != nil {
			t.Fatalf("run %d is not a date the browser can render: %v", i, r)
		}
		if at.Hour() != 9 || at.Minute() != 0 {
			t.Fatalf("run %d fires at %s, not at the hour asked for", i, at)
		}
		if wd := at.Weekday(); wd == time.Saturday || wd == time.Sunday {
			t.Fatalf("run %d lands on %s: Mon-Fri was asked for", i, wd)
		}
		if i > 0 && !at.After(prev) {
			t.Fatalf("runs must move forward, %s came after %s", at, prev)
		}
		prev = at
	}
}

func TestPreviewCarriesTheZoneTheDaemonActuallyFiresIn(t *testing.T) {
	_, out := previewSchedule(t, `{"schedule":"0 9 * * *"}`)
	if out["timezone"] == "" || out["timezone"] == nil {
		t.Fatal("the daemon fires on its own clock: without naming the zone, 09:00 in the form is a guess")
	}
	first, _ := out["next"].([]any)
	at, err := time.Parse(time.RFC3339, first[0].(string))
	if err != nil {
		t.Fatal(err)
	}
	_, want := time.Now().Zone()
	if _, got := at.Zone(); got != want {
		t.Fatalf("the preview must be stamped in the firing zone, got offset %d want %d", got, want)
	}
}

func TestPreviewExplainsABadScheduleInsteadOfFailing(t *testing.T) {
	code, out := previewSchedule(t, `{"schedule":"0 9 * * MON-FRI"}`)
	if code != 200 {
		t.Fatalf("a schedule the user is still typing is not a server error, got %d", code)
	}
	if out["ok"] != false || out["error"] == "" {
		t.Fatalf("the daemon's cron takes no day names; the form must be told why: %v", out)
	}
	if _, ok := out["next"]; ok {
		t.Fatalf("a schedule that cannot fire must show no runs at all: %v", out)
	}
}

func TestPreviewRefusesAnEmptySchedule(t *testing.T) {
	if code, _ := previewSchedule(t, `{"schedule":"   "}`); code != 400 {
		t.Fatalf("an empty schedule is a bad request, got %d", code)
	}
}

func TestPreviewHonoursASmallerCount(t *testing.T) {
	_, out := previewSchedule(t, `{"schedule":"*/15 * * * *","count":2}`)
	if runs, _ := out["next"].([]any); len(runs) != 2 {
		t.Fatalf("a caller asking for 2 runs gets 2, got %v", out["next"])
	}
}
