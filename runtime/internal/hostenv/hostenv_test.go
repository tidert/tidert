package hostenv

import "testing"

func TestLookup_OnlyWhatTheOperatorAllows(t *testing.T) {
	t.Setenv("ALLOWED_KEY", "a")
	t.Setenv("DAEMON_DSN", "postgres://secret")
	t.Cleanup(func() { Allow(false, nil) })

	Allow(false, nil)
	if _, ok := Lookup("DAEMON_DSN"); ok {
		t.Fatal("nothing is readable until the operator allows it")
	}
	Allow(false, []string{"ALLOWED_KEY", "MISSING"})
	if v, ok := Lookup("ALLOWED_KEY"); !ok || v != "a" {
		t.Fatalf("an allowed variable is read: %q %v", v, ok)
	}
	if _, ok := Lookup("DAEMON_DSN"); ok {
		t.Fatal("a variable outside the list is not read")
	}
	if _, ok := Lookup("MISSING"); ok {
		t.Fatal("an allowed but unset variable is unset")
	}
	Allow(true, nil)
	if v, ok := Lookup("DAEMON_DSN"); !ok || v != "postgres://secret" {
		t.Fatal("a single-user daemon may open everything")
	}
}
