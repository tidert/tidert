package sessionstore

import "testing"

func TestProjection_TurnRetry_SetsCurrentRetry(t *testing.T) {
	s := NewSessionState("s1")
	Apply(s, &Event{
		Type:      EventTurnRetry,
		SessionID: "s1",
		Retry: &RetryPayload{
			Attempt:   2,
			Max:       11,
			Message:   "Network error connecting to the AI provider.",
			Code:      "network_error",
			Category:  "network",
			RetryInMs: 1000,
			AtUnixMs:  123456,
		},
	})
	got := s.CurrentRetrySnapshot()
	if got == nil {
		t.Fatal("CurrentRetrySnapshot() = nil, want a snapshot")
	}
	if got.Attempt != 2 || got.Max != 11 || got.Category != "network" {
		t.Errorf("snapshot = %+v", got)
	}
}

func TestProjection_TurnStarted_ClearsCurrentRetry(t *testing.T) {
	s := NewSessionState("s1")
	Apply(s, &Event{
		Type:      EventTurnRetry,
		SessionID: "s1",
		Retry:     &RetryPayload{Attempt: 2, Max: 11},
	})
	if s.CurrentRetrySnapshot() == nil {
		t.Fatal("setup: CurrentRetrySnapshot() = nil after turn_retry")
	}
	Apply(s, &Event{
		Type:      EventTurnStarted,
		SessionID: "s1",
		Turn:      &TurnPayload{TurnID: "t2"},
	})
	if got := s.CurrentRetrySnapshot(); got != nil {
		t.Errorf("CurrentRetrySnapshot() = %+v, want nil after turn_started", got)
	}
}

func TestCurrentRetrySnapshot_ReturnsCopyNotAlias(t *testing.T) {
	s := NewSessionState("s1")
	Apply(s, &Event{
		Type:      EventTurnRetry,
		SessionID: "s1",
		Retry:     &RetryPayload{Attempt: 2, Max: 11},
	})
	got := s.CurrentRetrySnapshot()
	got.Attempt = 999
	again := s.CurrentRetrySnapshot()
	if again.Attempt != 2 {
		t.Errorf("mutating the returned snapshot leaked into state: Attempt = %d, want 2", again.Attempt)
	}
}

func TestCurrentRetrySnapshot_NilWhenNoRetry(t *testing.T) {
	s := NewSessionState("s1")
	if got := s.CurrentRetrySnapshot(); got != nil {
		t.Errorf("CurrentRetrySnapshot() = %+v, want nil on a fresh session", got)
	}
}
