package channels

import "testing"

// A channel-triggered app must actually get a reply delivered when
// configured with any of the "give the user something back" reply modes.
// ReplyExplicit had zero implementation - it fell through to the same
// WaitForReply=false as ReplyNone, so an app configured with it never
// received a reply, silently, with no error anywhere.
func TestToLaunchSpec_ReplyModes(t *testing.T) {
	cases := []struct {
		reply            string
		wantWaitForReply bool
		wantStreamReply  bool
	}{
		{ReplyAuto, true, false},
		{ReplyStream, false, true},
		{ReplyNone, false, false},
		{ReplyExplicit, true, false},
	}
	for _, c := range cases {
		spec := Activation{Reply: c.reply}.ToLaunchSpec("app1")
		if spec.WaitForReply != c.wantWaitForReply {
			t.Errorf("reply=%q: WaitForReply = %v, want %v", c.reply, spec.WaitForReply, c.wantWaitForReply)
		}
		if spec.StreamReply != c.wantStreamReply {
			t.Errorf("reply=%q: StreamReply = %v, want %v", c.reply, spec.StreamReply, c.wantStreamReply)
		}
	}
}

func TestToLaunchSpec_AReminderWakesItsOwnSession(t *testing.T) {
	exact := Activation{Session: "5e9bfef4", Owner: "user-1", ExactSession: true}.ToLaunchSpec("chat")
	if exact.SessionID != "5e9bfef4" {
		t.Fatalf("a reminder wakes the very session that set it: %q", exact.SessionID)
	}
	shared := Activation{Session: "ch-telegram-42", Owner: "user-1"}.ToLaunchSpec("bot")
	if shared.SessionID == "ch-telegram-42" {
		t.Fatal("a shared channel session stays scoped to its owner")
	}
}
