package tui

import (
	"testing"

	"github.com/fluxrt/fluxrt/clients/cli/internal/client"
)

func parallelChip(s *ChatScreen, callID string) (client.Message, bool) {
	for _, m := range s.messagesSnapshot() {
		if m.Role == "tool" && m.CallID == callID {
			return m, true
		}
	}
	return client.Message{}, false
}

func TestHandleEnvelope_ParallelProgressAdvancesChip(t *testing.T) {
	s := newSubAgentScreen()

	s.handleEnvelope(client.Envelope{
		Type: "tool_call", SessionID: "root", Seq: 1,
		Payload: map[string]any{"name": "context_builder.run_parallel", "call_id": "c1"},
	})
	if _, ok := parallelChip(s, "c1"); !ok {
		t.Fatalf("run_parallel chip not created")
	}

	s.handleEnvelope(client.Envelope{
		Type: "tool_progress", SessionID: "root", Seq: 2, CorrelationID: "c1",
		Payload: map[string]any{
			"name": "filesystem.read", "status": "completed",
			"metadata": map[string]any{"completed": float64(1), "total": float64(4)},
		},
	})
	chip, _ := parallelChip(s, "c1")
	if chip.ToolArg != "1/4 done" {
		t.Fatalf("after first child want ToolArg %q, got %q", "1/4 done", chip.ToolArg)
	}

	s.handleEnvelope(client.Envelope{
		Type: "tool_progress", SessionID: "root", Seq: 3, CorrelationID: "c1",
		Payload: map[string]any{
			"name": "filesystem.write", "status": "completed",
			"metadata": map[string]any{"completed": float64(2), "total": float64(4)},
		},
	})
	chip, _ = parallelChip(s, "c1")
	if chip.ToolArg != "2/4 done" {
		t.Fatalf("after second child want ToolArg %q, got %q", "2/4 done", chip.ToolArg)
	}

	tools := 0
	for _, m := range s.messagesSnapshot() {
		if m.Role == "tool" {
			tools++
		}
	}
	if tools != 1 {
		t.Fatalf("progress events must update in place, want 1 tool chip, got %d", tools)
	}

	before := len(s.messagesSnapshot())
	s.handleEnvelope(client.Envelope{
		Type: "tool_progress", SessionID: "root", Seq: 4, CorrelationID: "ghost",
		Payload: map[string]any{
			"name": "filesystem.read", "status": "completed",
			"metadata": map[string]any{"completed": float64(1), "total": float64(2)},
		},
	})
	if after := len(s.messagesSnapshot()); after != before {
		t.Fatalf("unknown-parent progress must not create a chip: %d -> %d", before, after)
	}
}
