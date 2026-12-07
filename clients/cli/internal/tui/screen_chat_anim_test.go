package tui

import (
	"testing"

	"github.com/fluxrt/fluxrt/clients/cli/internal/client"
	"github.com/fluxrt/fluxrt/clients/cli/internal/theme"
)

func TestAnimating_PendingTurnKeepsTickAlive(t *testing.T) {
	s := &ChatScreen{theme: theme.Default(), messages: NewMessages(theme.Default()), sessionID: "s1"}

	if s.animating() {
		t.Fatal("idle screen should not animate")
	}

	s.pendingTurn = true
	s.streamBuf = "partial reply so far"
	if !s.shimmering() {
		t.Fatal("working indicator must stay on during a pending turn (no chip running)")
	}
	if !s.animating() {
		t.Fatal("a pending turn must keep animating() true so the tick never freezes mid-turn")
	}

	s.messages.SetMessages([]client.Message{
		{Role: "tool", Content: "filesystem.read", CallID: "c1", Status: "running", Seq: 1},
	})
	if !s.messages.HasRunning() {
		t.Fatal("a running chip should report HasRunning() true")
	}
	if !s.shimmering() {
		t.Fatal("working indicator must stay on WHILE a tool chip executes (static chip text doesn't animate)")
	}

	s.pendingTurn = false
	s.streamBuf = ""
	s.messages.SetMessages(nil)
	if s.animating() {
		t.Fatal("after the turn ends with nothing else animating, animating() must be false")
	}
}
