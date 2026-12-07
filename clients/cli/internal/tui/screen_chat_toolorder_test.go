package tui

import (
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/clients/cli/internal/client"
	"github.com/fluxrt/fluxrt/clients/cli/internal/theme"
)

func TestHandleEnvelope_StreamingToolStaysAfterIntent(t *testing.T) {
	s := &ChatScreen{theme: theme.Default(), messages: NewMessages(theme.Default()), sessionID: "sess1"}
	s.messages.SetSize(80, 40)
	feed := func(typ string, seq uint64, payload map[string]any) {
		s.handleEnvelope(client.Envelope{Type: typ, SessionID: "sess1", Seq: seq, Payload: payload})
	}
	textParts := func(txt string) map[string]any {
		return map[string]any{"parts": []any{map[string]any{"type": "text", "text": txt}}}
	}

	feed("user_message", 2, map[string]any{"content": "clean up"})

	feed("assistant_delta", 3, textParts("I will delete the old pages."))

	feed("tool_call", 4, map[string]any{"call_id": "c1", "name": "filesystem.write", "status": "streaming", "live_tokens": float64(120)})
	feed("tool_call", 5, map[string]any{"call_id": "c1", "name": "filesystem.write", "status": "streaming", "live_tokens": float64(800)})

	feed("assistant_message", 6, map[string]any{"content": "I will delete the old pages."})

	feed("tool_call", 7, map[string]any{"call_id": "c1", "name": "filesystem.write", "status": "pending"})
	feed("tool_result", 8, map[string]any{"call_id": "c1", "name": "filesystem.write", "status": "completed", "duration_ms": float64(5)})

	snap := s.messagesSnapshot()
	iText, iTool := -1, -1
	for i := range snap {
		if snap[i].Role == "assistant" && strings.Contains(snap[i].Content, "delete the old pages") {
			iText = i
		}
		if snap[i].Role == "tool" && snap[i].CallID == "c1" {
			iTool = i
		}
	}
	if iText < 0 || iTool < 0 {
		t.Fatalf("missing intent(%d) or tool chip(%d) in %+v", iText, iTool, snap)
	}
	if iText > iTool {
		t.Fatalf("ORDER BROKEN: tool chip (idx %d) renders before the intent text (idx %d)", iTool, iText)
	}

	n := 0
	for i := range snap {
		if snap[i].Role == "tool" && snap[i].CallID == "c1" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("expected exactly 1 tool chip, got %d", n)
	}
}

func TestHandleEnvelope_ToolOverlaySurvivesCommitClearsAtTurnEnd(t *testing.T) {
	s := &ChatScreen{theme: theme.Default(), messages: NewMessages(theme.Default()), sessionID: "s"}
	s.messages.SetSize(80, 40)
	feed := func(typ string, seq uint64, payload map[string]any) {
		s.handleEnvelope(client.Envelope{Type: typ, SessionID: "s", Seq: seq, Payload: payload})
	}

	feed("tool_call", 3, map[string]any{"call_id": "stream-a", "name": "filesystem.write", "status": "streaming", "live_tokens": float64(154)})
	feed("tool_call", 4, map[string]any{"call_id": "stream-b", "name": "filesystem.write", "status": "streaming", "live_tokens": float64(74)})
	if len(s.streamingToolIDs) != 2 {
		t.Fatalf("expected 2 live streaming lines, got %d", len(s.streamingToolIDs))
	}

	feed("assistant_message", 5, map[string]any{"content": "done"})
	if len(s.streamingToolIDs) != 2 {
		t.Fatalf("overlay must survive the message commit (tools still in flight), got %d", len(s.streamingToolIDs))
	}

	feed("tool_result", 6, map[string]any{"call_id": "stream-a", "name": "filesystem.write", "status": "completed", "duration_ms": float64(3)})
	if len(s.streamingToolIDs) != 1 {
		t.Fatalf("result must clear only its own overlay line, got %d", len(s.streamingToolIDs))
	}

	feed("turn_ended", 7, map[string]any{"status": "completed"})
	if len(s.streamingToolIDs) != 0 {
		t.Fatalf("streaming overlay leaked past the turn: %v", s.streamingToolIDs)
	}
}

func TestHandleEnvelope_IntermediateMessageVisibleInView(t *testing.T) {
	s := &ChatScreen{theme: theme.Default(), messages: NewMessages(theme.Default()), sessionID: "s"}
	s.messages.SetSize(80, 40)
	feed := func(typ string, seq uint64, payload map[string]any) {
		s.handleEnvelope(client.Envelope{Type: typ, SessionID: "s", Seq: seq, Payload: payload})
	}
	textParts := func(txt string) map[string]any {
		return map[string]any{"parts": []any{map[string]any{"type": "text", "text": txt}}}
	}

	feed("user_message", 1, map[string]any{"content": "build it"})
	feed("assistant_delta", 2, textParts("Je vais creer le projet."))
	feed("tool_call", 3, map[string]any{"call_id": "c1", "name": "filesystem.write", "status": "streaming", "live_tokens": float64(50)})
	feed("assistant_message", 4, map[string]any{"content": "Je vais creer le projet."})
	feed("tool_call", 5, map[string]any{"call_id": "c1", "name": "filesystem.write", "status": "pending"})
	feed("tool_result", 6, map[string]any{"call_id": "c1", "name": "filesystem.write", "status": "completed", "duration_ms": float64(4)})

	v := stripANSI(s.messages.View())
	if !strings.Contains(v, "Je vais creer le projet") {
		t.Fatalf("intermediate agent message NOT visible in view:\n%q", v)
	}
}
