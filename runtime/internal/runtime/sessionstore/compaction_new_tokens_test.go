package sessionstore

import "testing"

// After a compaction, the used-token total must drop to the exact new size
// the compactor computed and put on the event. Before this was wired, the
// projection trimmed the messages but left ContextTokens at its
// pre-compaction value, so the gauge stayed frozen AND the per-round pressure
// guard re-compacted on the next turn (used was still above the trigger),
// behaving as if the first compaction had freed nothing.
func TestProjection_CompactionAppliesNewContextTokens(t *testing.T) {
	s := NewSessionState("s1")

	// A prior real usage put the total near the top of the window.
	Apply(s, &Event{
		Seq: 20, Type: EventContextTokens, SessionID: "s1",
		CtxTokens: &ContextTokensPayload{Total: 380000, System: 4000, Tools: 6000, Messages: 370000},
	})
	if got := s.Snapshot().ContextTokens; got != 380000 {
		t.Fatalf("pre-compaction total = %d, want 380000", got)
	}

	Apply(s, &Event{
		Seq: 21, Type: EventContextCompacted, SessionID: "s1",
		CtxCompact: &ContextCompactPayload{
			CutoffSeq:        15,
			Summary:          "recap",
			Strategy:         "summarize",
			MessagesDropped:  8,
			TokensBefore:     370000,
			TokensFreed:      330000,
			NewContextTokens: 50000,
			Source:           TokenSourceExact,
		},
	})

	if got := s.Snapshot().ContextTokens; got != 50000 {
		t.Fatalf("post-compaction total = %d, want 50000 (NewContextTokens applied)", got)
	}
	// The stale provider anchor must be cleared too, so it can't re-inflate the
	// resolved used-total right back to the pre-compaction number.
	if got := s.Snapshot().ContextProviderTokens; got != 0 {
		t.Fatalf("ContextProviderTokens = %d, want 0 after compaction", got)
	}
}

// A compaction event without a computed size (e.g. an older event, or the
// aborted path with CutoffSeq 0) must not zero or corrupt the total.
func TestProjection_CompactionWithoutNewTokensLeavesTotal(t *testing.T) {
	s := NewSessionState("s1")
	Apply(s, &Event{
		Seq: 20, Type: EventContextTokens, SessionID: "s1",
		CtxTokens: &ContextTokensPayload{Total: 120000},
	})
	Apply(s, &Event{
		Seq: 21, Type: EventContextCompacted, SessionID: "s1",
		CtxCompact: &ContextCompactPayload{
			CutoffSeq: 15, Summary: "recap", Strategy: "summarize", MessagesDropped: 3,
			// NewContextTokens omitted (0).
		},
	})
	if got := s.Snapshot().ContextTokens; got != 120000 {
		t.Fatalf("total = %d, want 120000 unchanged when no NewContextTokens", got)
	}
}
