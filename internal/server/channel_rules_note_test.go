package server

import (
	"strings"
	"testing"
)

func TestRulesChangeNote_TellsTheAgentWhatIsInForceNow(t *testing.T) {
	if rulesFingerprint("a", "b") == rulesFingerprint("a", "") || rulesFingerprint(" a ", "b") != rulesFingerprint("a", "b") {
		t.Fatal("the fingerprint follows the rules, not their spacing")
	}
	removed := rulesChangeNote("", "")
	if !strings.Contains(removed, "removed") || !strings.Contains(removed, "Stop applying") {
		t.Fatalf("a removal says so: %q", removed)
	}
	changed := rulesChangeNote("Dates JJ/MM/AAAA", "Commence par 🥖")
	if !strings.Contains(changed, "Dates JJ/MM/AAAA") || !strings.Contains(changed, "Commence par 🥖") || !strings.Contains(changed, "no longer applies") {
		t.Fatalf("a change lists what is in force: %q", changed)
	}
}
