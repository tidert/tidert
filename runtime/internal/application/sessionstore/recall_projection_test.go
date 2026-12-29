package sessionstore

import (
	"context"
	"testing"
	"time"
)

func TestRecall_ABlockIsImmutableSurvivesRotationAndLeavesWithItsMessage(t *testing.T) {
	paths := NewPaths(t.TempDir())
	sid := "sess-recall"
	events := setupSession(t, paths, sid, 20)
	now := time.Now().UnixNano()
	extra := []Event{
		{Seq: 21, Type: EventContextRecalled, SessionID: sid, TsUnixNano: now, Recall: &RecallPayload{TargetSeq: 17, Text: "<recalled>A</recalled>", Seqs: []uint64{1}}},
		{Seq: 22, Type: EventContextRecalled, SessionID: sid, TsUnixNano: now, Recall: &RecallPayload{TargetSeq: 17, Text: "<recalled>B</recalled>"}},
		{Seq: 23, Type: EventContextRecalled, SessionID: sid, TsUnixNano: now, Recall: &RecallPayload{TargetSeq: 5, Text: "<recalled>old</recalled>"}},
	}
	writeEventsTo(t, paths.EventsFile(sid), extra)
	events = append(events, extra...)
	state := buildStateFromEvents(events)
	if r, ok := RecallFor(state.Snapshot().Recalls, 17); !ok || r.Text != "<recalled>A</recalled>" {
		t.Fatalf("the first block for a message must win and never change: %+v", r)
	}

	c := NewCompactor(CompactorConfig{Paths: paths, MaxConcurrent: 1})
	if _, err := c.Compact(context.Background(), state, CompactOptions{TruncateMode: TruncateSync}); err != nil {
		t.Fatalf("compact: %v", err)
	}
	loaded, err := Load(paths, sid, LoadOptions{Mode: JSONLStrict})
	if err != nil {
		t.Fatal(err)
	}
	snap := loaded.State.Snapshot()
	if r, ok := RecallFor(snap.Recalls, 17); !ok || r.Text != "<recalled>A</recalled>" || len(r.Seqs) != 1 {
		t.Fatalf("the block did not survive log rotation and reload: %+v", snap.Recalls)
	}

	cut := Event{Seq: loaded.State.LastSeq + 1, Type: EventContextCompacted, SessionID: sid, TsUnixNano: now,
		CtxCompact: &ContextCompactPayload{CutoffSeq: 10, Strategy: "summarize", Summary: "recap"}}
	Apply(loaded.State, &cut)
	snap = loaded.State.Snapshot()
	if _, ok := RecallFor(snap.Recalls, 5); ok {
		t.Fatal("a block whose message left the view must leave with it")
	}
	if _, ok := RecallFor(snap.Recalls, 17); !ok {
		t.Fatal("a block whose message is still in view must stay")
	}
	if !(Event{Type: EventContextRecalled}).HiddenFromClient() {
		t.Fatal("recalled blocks are context for the model, not messages for the client")
	}
}

func TestRecall_CompactionCapsAccumulatedInViewRecallBytesKeepingNewestSorted(t *testing.T) {
	s := NewSessionState("sess-recall-cap")
	now := time.Now().UnixNano()
	bigBlock := "<recalled>" + string(make([]byte, 4500)) + "</recalled>"
	for seq := uint64(1); seq <= 10; seq++ {
		Apply(s, &Event{
			Seq: seq * 2, Type: EventUserMessage, SessionID: "sess-recall-cap", TsUnixNano: now,
			Message: &MessagePayload{Role: "user", Content: "msg"},
		})
		Apply(s, &Event{
			Seq: seq*2 + 1, Type: EventContextRecalled, SessionID: "sess-recall-cap", TsUnixNano: now,
			Recall: &RecallPayload{TargetSeq: seq * 2, Text: bigBlock, Seqs: []uint64{1}},
		})
	}
	// Before compaction: all 10 blocks (~45 KB) remain untouched so mid-turn KV prompt cache never mutates.
	if got := len(s.Snapshot().Recalls); got != 10 {
		t.Fatalf("pre-compaction recalls = %d, want 10", got)
	}

	// On compaction (CutoffSeq=4), kept messages are seq 6..20, and kept recalls must be capped <= maxCompactedRecallBytes (14 KB -> 3 newest blocks: 16, 18, 20).
	Apply(s, &Event{
		Seq: 100, Type: EventContextCompacted, SessionID: "sess-recall-cap", TsUnixNano: now,
		CtxCompact: &ContextCompactPayload{CutoffSeq: 4, Strategy: "summarize", Summary: "recap"},
	})
	kept := s.Snapshot().Recalls
	totalBytes := 0
	for i, r := range kept {
		totalBytes += len(r.Text)
		if i > 0 && kept[i-1].TargetSeq >= r.TargetSeq {
			t.Fatalf("kept recalls not strictly sorted by TargetSeq: %+v", kept)
		}
	}
	if totalBytes > maxCompactedRecallBytes {
		t.Fatalf("post-compaction recall bytes = %d, want <= %d", totalBytes, maxCompactedRecallBytes)
	}
	if _, ok := RecallFor(kept, 20); !ok {
		t.Fatalf("expected newest recall TargetSeq=20 retained, got %+v", kept)
	}
}

