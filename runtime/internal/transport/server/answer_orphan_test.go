package server

import (
	"context"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

func TestQuestions_ACardWhoseTurnDiedIsClosedByTheUsersNextMessage(t *testing.T) {
	h := sarahHarness(t)
	d := h.daemon
	ctx := context.Background()
	add := func(ev sessionstore.Event) {
		c, cancel := appendCtx(ctx)
		defer cancel()
		if _, err := d.sessionStore.AppendDurable(c, ev); err != nil {
			t.Fatal(err)
		}
	}
	add(sessionstore.Event{Type: sessionstore.EventSessionStarted, SessionID: "s-q", AppID: "ava-onboarding", UserID: "alice", Meta: &sessionstore.MetaPayload{Title: "t"}})
	// The card was asked, then the daemon restarted: no turn waits on it any more.
	add(sessionstore.Event{Type: sessionstore.EventApprovalRequest, SessionID: "s-q", AppID: "ava-onboarding", UserID: "alice",
		Approval: &sessionstore.ApprovalPayload{ID: "card-1", Kind: "question"}})
	add(sessionstore.Event{Type: sessionstore.EventApprovalRequest, SessionID: "s-q", AppID: "ava-onboarding", UserID: "alice",
		Approval: &sessionstore.ApprovalPayload{ID: "tool-1", Kind: "tool"}})

	if n := d.closeOrphanQuestions(ctx, "ava-onboarding", "s-q", "alice", "I sent you 2 photos of my products."); n != 1 {
		t.Fatalf("the stale card is closed, only it: %d", n)
	}
	st, _ := d.sessionStore.State("s-q")
	snap := st.Snapshot()
	if ap := snap.Approvals["card-1"]; ap == nil || ap.Status != "granted" || ap.Reason != "I sent you 2 photos of my products." {
		t.Fatalf("answered with the user's message: %+v", ap)
	}
	if ap := snap.Approvals["tool-1"]; ap == nil || ap.Status != "pending" {
		t.Fatalf("a tool approval is never answered by a message: %+v", ap)
	}
	if n := d.closeOrphanQuestions(ctx, "ava-onboarding", "s-q", "alice", "again"); n != 0 {
		t.Fatal("a card is closed once")
	}
}

func TestQuestions_ACardLostInARestartIsAskedAgainWhenItsUserComesBack(t *testing.T) {
	h := sarahHarness(t)
	d := h.daemon
	if d.sessionRunner == nil {
		t.Skip("no session runner in this harness")
	}
	ctx := context.Background()
	add := func(ev sessionstore.Event) {
		c, cancel := appendCtx(ctx)
		defer cancel()
		if _, err := d.sessionStore.AppendDurable(c, ev); err != nil {
			t.Fatal(err)
		}
	}
	add(sessionstore.Event{Type: sessionstore.EventSessionStarted, SessionID: "s-r", AppID: "ava-onboarding", UserID: "alice", Meta: &sessionstore.MetaPayload{Title: "t"}})
	add(sessionstore.Event{Type: sessionstore.EventApprovalRequest, SessionID: "s-r", AppID: "ava-onboarding", UserID: "alice",
		Approval: &sessionstore.ApprovalPayload{ID: "card-r", Kind: "question", Status: "pending", Reason: "On garde le prix affiché ?"}})

	if d.reaskOrphanQuestion(ctx, "s-r", "bob", "") {
		t.Fatal("only the conversation's own user brings the card back")
	}
	if !d.reaskOrphanQuestion(ctx, "s-r", "alice", "") {
		t.Fatal("the agent asks the lost card again when its user comes back")
	}
	st, _ := d.sessionStore.State("s-r")
	snap := st.Snapshot()
	if ap := snap.Approvals["card-r"]; ap == nil || ap.Status == "pending" {
		t.Fatalf("the lost card is closed so it never shows twice: %+v", ap)
	}
	asked := false
	for _, m := range snap.Messages {
		if m.Role == "system" && strings.Contains(m.Content, "On garde le prix affiché ?") && strings.Contains(m.Content, "Ask it again") {
			asked = true
		}
	}
	if !asked {
		t.Fatal("the agent is told to ask the same question again")
	}
	if d.reaskOrphanQuestion(ctx, "s-r", "alice", "") {
		t.Fatal("a lost card is asked again once")
	}
}
