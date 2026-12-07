package toolcall

import "testing"

// objToArgs is the chokepoint for every text-format tool-call parser. A model
// that double-encodes a shell command used to make it return {} (all args
// dropped). Repair must rescue the args instead.
func TestObjToArgs_RepairsBrokenShellCommand(t *testing.T) {
	cases := []string{
		`{"command":"echo \"cycle $(date +\%H:\%M:\%S)\"","watch":true}`,
		"{\"command\":\"echo hello\nworld\"}",
		"{\"command\":\"echo\tfoo\"}",
	}
	for i, s := range cases {
		got := objToArgs(s)
		if len(got) == 0 {
			t.Errorf("case %d: objToArgs returned empty (args dropped): %s", i, s)
			continue
		}
		if _, ok := got["command"]; !ok {
			t.Errorf("case %d: command missing: %v", i, got)
		}
	}
}

func TestObjToArgs_ValidUnchanged(t *testing.T) {
	got := objToArgs(`{"command":"echo \"ok\"","watch":true}`)
	if got["command"] != `echo "ok"` || got["watch"] != true {
		t.Fatalf("valid args mangled: %v", got)
	}
}

// End-to-end through the Hermes <tool_call> parser (the path most local/open
// models take): a double-encoded command must not drop the whole call.
func TestHermes_RepairsBrokenCommand(t *testing.T) {
	content := "<tool_call>{\"name\":\"bash.run\",\"arguments\":{\"command\":\"echo \\\"hi $(date +\\%s)\\\"\"}}</tool_call>"
	calls, _, ok := hermesTags{}.Parse(content)
	if !ok || len(calls) != 1 {
		t.Fatalf("expected 1 call, got ok=%v calls=%v", ok, calls)
	}
	if calls[0].Name != "bash.run" {
		t.Fatalf("name = %q", calls[0].Name)
	}
	if _, has := calls[0].Arguments["command"]; !has {
		t.Fatalf("command dropped: %v", calls[0].Arguments)
	}
}
