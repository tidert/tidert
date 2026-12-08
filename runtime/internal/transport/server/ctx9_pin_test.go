package server

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/contextcompact"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

func pinSession(t *testing.T, bus *sessionstore.Bus, sid string, users []string, steps int) {
	for _, u := range users {
		e6Append(t, bus, sid, "user", u)
	}
	for i := 0; i < steps; i++ {
		e6Append(t, bus, sid, "assistant", fmt.Sprintf("step %d ", i)+strings.Repeat("x", 4000))
	}
}

func ctx9View(snap sessionstore.SessionSnapshot) []sessionstore.Message {
	cc := snap.ContextCompaction
	if cc == nil {
		return snap.Messages
	}
	recap, _ := contextcompact.EffectiveSummary(snap)
	return contextcompact.ApplyViewPinned(snap.Messages, cc.CutoffSeq, recap, cc.PinnedSeqs)
}

func TestCtx9_WithoutPinTheRunningTurnIsNeverCut(t *testing.T) {
	bus := newCompactorTestBus(t)
	c := newContextCompactor(bus, appsWithBrain(), &fakeLLM{reply: "S"}, discardLog())
	c.modelWindow = func(string) int { return 8000 }
	sid := "pin-off"
	pinSession(t, bus, sid, []string{"INSTRUCTION fix the parser"}, 12)
	if err := c.CompactSession(context.Background(), sid, "truncate", 4); err != nil {
		t.Fatal(err)
	}
	snap := mustSnap(t, bus, sid)
	if snap.ContextCompaction != nil && snap.ContextCompaction.CutoffSeq > 0 {
		t.Fatalf("cutoff moved inside the running turn without pinning: %d", snap.ContextCompaction.CutoffSeq)
	}
}

func TestCtx9_PinKeepsTheInstructionWhenTheCutoffPassesIt(t *testing.T) {
	bus := newCompactorTestBus(t)
	c := newContextCompactor(bus, appsWithBrain(), &fakeLLM{reply: "S"}, discardLog())
	c.modelWindow = func(string) int { return 8000 }
	c.pin = true
	sid := "pin-on"
	pinSession(t, bus, sid, []string{"INSTRUCTION fix the parser"}, 12)
	before := len(mustSnap(t, bus, sid).Messages)
	if err := c.CompactSession(context.Background(), sid, "truncate", 4); err != nil {
		t.Fatal(err)
	}
	snap := mustSnap(t, bus, sid)
	cc := snap.ContextCompaction
	if cc == nil || cc.CutoffSeq == 0 {
		t.Fatal("pinning did not let the cutoff enter the running turn")
	}
	if len(cc.PinnedSeqs) != 1 {
		t.Fatalf("pinned = %v, want the instruction only", cc.PinnedSeqs)
	}
	view := ctx9View(snap)
	if len(view) >= before {
		t.Fatalf("nothing was removed: %d of %d messages in view", len(view), before)
	}
	found := false
	for _, m := range view {
		if m.Role == "user" && strings.Contains(m.Content, "INSTRUCTION fix the parser") {
			found = true
		}
	}
	if !found {
		t.Fatal("the instruction left the view")
	}
	pinSession(t, bus, sid, nil, 12)
	if err := c.CompactSession(context.Background(), sid, "truncate", 4); err != nil {
		t.Fatal(err)
	}
	snap = mustSnap(t, bus, sid)
	found = false
	for _, m := range ctx9View(snap) {
		if m.Role == "user" && strings.Contains(m.Content, "INSTRUCTION fix the parser") {
			found = true
		}
	}
	if !found {
		t.Fatal("the instruction left the view at the second compaction")
	}
}

func TestCtx9_ReserveKeepsRecentUserMessagesAndReleasesOldOnes(t *testing.T) {
	bus := newCompactorTestBus(t)
	c := newContextCompactor(bus, appsWithBrain(), &fakeLLM{reply: "S"}, discardLog())
	c.modelWindow = func(string) int { return 8000 }
	c.pin = true
	c.userReserve = 30
	sid := "pin-reserve"
	old := "OLD " + strings.Repeat("o", 400)
	pinSession(t, bus, sid, []string{old}, 2)
	pinSession(t, bus, sid, []string{"RECENT constraint never touch prod"}, 2)
	pinSession(t, bus, sid, []string{"INSTRUCTION fix the parser"}, 12)
	if err := c.CompactSession(context.Background(), sid, "truncate", 4); err != nil {
		t.Fatal(err)
	}
	snap := mustSnap(t, bus, sid)
	var texts []string
	for _, m := range ctx9View(snap) {
		if m.Role == "user" {
			texts = append(texts, m.Content)
		}
	}
	joined := strings.Join(texts, "\n")
	if !strings.Contains(joined, "INSTRUCTION") || !strings.Contains(joined, "RECENT constraint") {
		t.Fatalf("the instruction and the recent user message must stay: %q", joined)
	}
	if strings.Contains(joined, "OLD ") {
		t.Fatal("a user message beyond the reserve stayed pinned")
	}
	reloaded, err := bus.State(sid)
	if err != nil || reloaded == nil {
		t.Fatal(err)
	}
}
