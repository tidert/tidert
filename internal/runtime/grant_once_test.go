package runtime

import "testing"

func TestGrantOnce_AllowsTheExactActionOnlyOnce(t *testing.T) {
	e := &Engine{}
	params := map[string]any{"command": "mkdir -p dossier"}
	e.GrantOnce("s1", "bash.run", params)
	if e.consumeOnce("s1", "bash", "run", map[string]any{"command": "rm -rf /"}) {
		t.Fatal("a different command must not be granted")
	}
	if e.consumeOnce("s2", "bash", "run", params) {
		t.Fatal("another session must not be granted")
	}
	if !e.consumeOnce("s1", "bash", "run", params) {
		t.Fatal("the approved action must be granted")
	}
	if e.consumeOnce("s1", "bash", "run", params) {
		t.Fatal("the grant must be used only once")
	}
}
