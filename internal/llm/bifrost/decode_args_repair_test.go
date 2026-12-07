package bifrost

import "testing"

// A model that double-encodes a shell command inside tool-call arguments used
// to break the whole arg JSON, and decodeArgs returned nil — dropping EVERY
// argument (the agent then saw "command vide" / "JSON invalide"). The lenient
// repair fallback must rescue these instead.
func TestDecodeArgs_RepairsBrokenShellCommand(t *testing.T) {
	cases := []string{
		// lone backslash before a non-escape char (botched `\"` → `\%`)
		`{"command":"echo \"cycle $(date +\%H:\%M:\%S)\"","watch":true,"interval":3}`,
		// raw newline inside the string
		"{\"command\":\"echo hello\nworld\",\"watch\":true}",
		// raw tab inside the string
		"{\"command\":\"echo\tfoo\",\"watch\":true}",
	}
	for i, s := range cases {
		got := decodeArgs(s)
		if got == nil {
			t.Errorf("case %d: decodeArgs returned nil (all args dropped) for: %s", i, s)
			continue
		}
		if _, ok := got["command"]; !ok {
			t.Errorf("case %d: command missing from decoded args: %v", i, got)
		}
		if got["watch"] != true {
			t.Errorf("case %d: watch flag lost: %v", i, got)
		}
	}
}

// Well-formed args must be untouched — the repair only runs after a real parse
// failure, never on the happy path.
func TestDecodeArgs_ValidUnchanged(t *testing.T) {
	got := decodeArgs(`{"command":"echo \"ok\"","watch":true}`)
	if got == nil || got["command"] != `echo "ok"` || got["watch"] != true {
		t.Fatalf("valid args mangled: %v", got)
	}
}
