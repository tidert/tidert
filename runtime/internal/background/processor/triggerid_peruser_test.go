package processor

import "testing"

func TestTriggerIDForUser_UniquePerUser(t *testing.T) {
	app, prov := "lead-triage", "inbox"
	a := TriggerIDForUser(app, prov, "user-a")
	b := TriggerIDForUser(app, prov, "user-b")
	if a == b {
		t.Fatalf("two users must get distinct trigger ids, both = %s", a)
	}
	// Stable for the same user.
	if a2 := TriggerIDForUser(app, prov, "user-a"); a2 != a {
		t.Fatalf("same user must be stable: %s != %s", a, a2)
	}
	// Empty bound user falls back to the shared (app,provider) id.
	if got, want := TriggerIDForUser(app, prov, ""), TriggerID(app, prov); got != want {
		t.Fatalf("empty user must equal shared id: %s != %s", got, want)
	}
}
