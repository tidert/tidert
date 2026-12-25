package envvar

import (
	"testing"
	"time"
)

func TestBool_TakesEverySpellingAndRefusesTheRest(t *testing.T) {
	for v, want := range map[string]bool{"": false, "0": false, "false": false, "Off": false, "no": false, "1": true, "true": true, "TRUE": true, " on ": true, "yes": true} {
		t.Setenv("X_FLAG", v)
		var r Reader
		if got := r.Bool("X_FLAG"); got != want || r.Err() != nil {
			t.Errorf("%q: %v %v, want %v", v, got, r.Err(), want)
		}
	}
	t.Setenv("X_FLAG", "enabled")
	var r Reader
	if r.Bool("X_FLAG") || r.Err() == nil {
		t.Fatal("an unknown value must be refused, not read as off")
	}
}

func TestStrict_TakesOnlyOneOrZero(t *testing.T) {
	for v, want := range map[string]bool{"": false, "0": false, "1": true} {
		t.Setenv("X_FLAG", v)
		var r Reader
		if got := r.Strict("X_FLAG"); got != want || r.Err() != nil {
			t.Errorf("%q: %v %v", v, got, r.Err())
		}
	}
	for _, v := range []string{"true", "on", "yes"} {
		t.Setenv("X_FLAG", v)
		var r Reader
		if r.Strict("X_FLAG") || r.Err() == nil {
			t.Errorf("%q must be refused, not taken as on", v)
		}
	}
}

func TestNumbers_AnUnreadableValueIsRefusedNotReplacedByTheDefault(t *testing.T) {
	t.Setenv("X_N", "10m")
	var r Reader
	if r.Int("X_N", 5) != 5 || r.Seconds("X_N", 5) != 5*time.Second || r.Err() == nil {
		t.Fatal("10m must be reported")
	}
	t.Setenv("X_N", " 42 ")
	r = Reader{}
	if r.Int("X_N", 5) != 42 || r.Int64("X_N", 5) != 42 || r.Float("X_N", 1) != 42 || r.Seconds("X_N", 5) != 42*time.Second || r.Err() != nil {
		t.Fatalf("42: %v", r.Err())
	}
	t.Setenv("X_N", "")
	r = Reader{}
	if r.Int("X_N", 5) != 5 || r.Err() != nil {
		t.Fatal("an empty value keeps the default")
	}
}
