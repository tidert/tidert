package sessionstore

import "testing"

func TestProjection_SessionInterrupt_SetsInterrupted(t *testing.T) {
	s := NewSessionState("s1")
	Apply(s, &Event{Type: EventSessionInterrupt, SessionID: "s1"})
	if !s.Interrupted {
		t.Fatal("Interrupted = false, want true after session_interrupt")
	}
}

// TestProjection_TurnStarted_ClearsInterrupted is the fix for a real bug: a
// turn that was aborted, then retried to a genuinely successful completion,
// kept showing "interrupted" on every future reopen of the session -
// Interrupted was set on session_interrupt but never reset, so it described
// "was this session EVER interrupted" instead of "did the most recent turn
// end interrupted". Starting a new turn means the user is retrying; whatever
// happened to the previous attempt is stale the moment this one begins.
func TestProjection_TurnStarted_ClearsInterrupted(t *testing.T) {
	s := NewSessionState("s1")
	Apply(s, &Event{Type: EventSessionInterrupt, SessionID: "s1"})
	if !s.Interrupted {
		t.Fatal("setup: Interrupted = false after session_interrupt")
	}
	Apply(s, &Event{
		Type:      EventTurnStarted,
		SessionID: "s1",
		Turn:      &TurnPayload{TurnID: "t2"},
	})
	if s.Interrupted {
		t.Error("Interrupted = true, want false after a new turn starts")
	}
}

// TestProjection_SessionInterrupt_ReassertsAfterTurnStarted proves the reset
// isn't one-shot: if the RETRY turn is itself interrupted, the flag must
// still end up true, not stuck false from the earlier reset.
func TestProjection_SessionInterrupt_ReassertsAfterTurnStarted(t *testing.T) {
	s := NewSessionState("s1")
	Apply(s, &Event{Type: EventSessionInterrupt, SessionID: "s1"})
	Apply(s, &Event{
		Type:      EventTurnStarted,
		SessionID: "s1",
		Turn:      &TurnPayload{TurnID: "t2"},
	})
	if s.Interrupted {
		t.Fatal("setup: Interrupted = true right after turn_started, want false")
	}
	Apply(s, &Event{Type: EventSessionInterrupt, SessionID: "s1"})
	if !s.Interrupted {
		t.Error("Interrupted = false, want true after the retried turn is itself interrupted")
	}
}
