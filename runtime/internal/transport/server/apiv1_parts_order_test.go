package server

import (
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/pkg/harness/sessionstore"
)

func TestV1BuildRichMessages_KeepsStandaloneQuestionsInChronologicalTurnAndPage(t *testing.T) {
	d := &Daemon{}
	t0 := time.Date(2026, 12, 29, 3, 0, 0, 0, time.UTC).UnixNano()

	snap := sessionstore.SessionSnapshot{
		SessionID: "sess-1",
		AppID:     "tidecode",
		LastSeq:   60,
		Messages: []sessionstore.Message{
			{Seq: 10, Role: "user", Content: "Turn 1 prompt", TsUnixNano: t0},
			{Seq: 15, Role: "assistant", Content: "Before asking question 1", TsUnixNano: t0 + int64(2*time.Second)},
			// Question 1 asked at seq=18 (t0+3s) - AFTER assistant msg ts (t0+2s) and BEFORE user Turn 2 (seq=30, t0+10m).
			{Seq: 30, Role: "user", Content: "Turn 2 prompt", TsUnixNano: t0 + int64(10*time.Minute)},
			{Seq: 35, Role: "assistant", ToolCallIDs: []string{"call_a"}, TsUnixNano: t0 + int64(10*time.Minute+2*time.Second)},
		},
		ToolCalls: map[string]*sessionstore.ToolCallState{
			"call_a": {
				CallID:       "call_a",
				Name:         "bash.run",
				Status:       "completed",
				Arguments:    map[string]any{"command": "echo first"},
				StartedSeq:   36,
				CompletedSeq: 37,
				StartedAt:    t0 + int64(10*time.Minute+2*time.Second),
				CompletedAt:  t0 + int64(10*time.Minute+3*time.Second),
			},
			"call_b": {
				CallID:       "call_b",
				Name:         "bash.run",
				Status:       "completed",
				Arguments:    map[string]any{"command": "echo after_q2"},
				StartedSeq:   50,
				CompletedSeq: 51,
				StartedAt:    t0 + int64(11*time.Minute),
				CompletedAt:  t0 + int64(11*time.Minute+2*time.Second),
			},
		},
		Approvals: map[string]*sessionstore.ApprovalState{
			"q1": {
				ID:         "q1",
				Kind:       "question",
				Status:     "granted",
				RequestSeq: 18,
				CreatedAt:  t0 + int64(3*time.Second),
				ResolvedAt: t0 + int64(5*time.Minute),
				Payload:    map[string]any{"question": "First question?"},
			},
			"q2": {
				ID:         "q2",
				Kind:       "question",
				Status:     "granted",
				RequestSeq: 42,
				CreatedAt:  t0 + int64(10*time.Minute+10*time.Second),
				ResolvedAt: t0 + int64(10*time.Minute+30*time.Second),
				Payload:    map[string]any{"question": "Second mid-stream question?"},
			},
		},
	}

	// 1. Full fetch: q1 MUST attach to Turn 1's assistant message (seq 15), NOT leak to Turn 2;
	// and in Turn 2's trailing parts, q2 (seq 42) MUST appear BEFORE call_b (seq 50).
	data, next := d.v1BuildRichMessages("sess-1", "tidecode", snap, 0, 50)
	if next != nil {
		t.Fatalf("expected single page, got next_cursor=%v", next)
	}
	if len(data) != 4 {
		t.Fatalf("expected 4 messages, got %d", len(data))
	}

	turn1AsstParts, _ := data[1]["parts"].([]map[string]any)
	foundQ1InTurn1 := false
	for _, p := range turn1AsstParts {
		if p["type"] == "approval" && p["id"] == "q1" {
			foundQ1InTurn1 = true
		}
	}
	if !foundQ1InTurn1 {
		t.Fatalf("expected q1 attached to Turn 1 assistant message, got parts=%+v", turn1AsstParts)
	}

	turn2AsstParts, _ := data[3]["parts"].([]map[string]any)
	var ids []string
	for _, p := range turn2AsstParts {
		if id, _ := p["id"].(string); id != "" {
			ids = append(ids, id)
		}
	}
	// Expected chronological order in Turn 2: call_a (seq 36), q2 (seq 42), call_b (seq 50) — and NO q1!
	if len(ids) != 3 || ids[0] != "call_a" || ids[1] != "q2" || ids[2] != "call_b" {
		t.Fatalf("expected Turn 2 parts order [call_a, q2, call_b], got %v", ids)
	}

	// 2. Paginated second page (after=15): q1 from Page 1 must NOT re-appear in Page 2 trailing!
	page2, _ := d.v1BuildRichMessages("sess-1", "tidecode", snap, 15, 50)
	for _, item := range page2 {
		parts, _ := item["parts"].([]map[string]any)
		for _, p := range parts {
			if p["id"] == "q1" {
				t.Fatalf("q1 from page 1 leaked onto page 2: %+v", item)
			}
		}
	}
}
