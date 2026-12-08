package server

import (
	"context"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/contextcompact"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

func TestCTX8_HotPathTruncatesInstantlyOnlyWhenEnabled(t *testing.T) {
	bus := newCompactorTestBus(t)
	sid := "ctx8-hotpath"
	seedWithApp(t, bus, sid, "app1", 12)
	llm := &fakeLLM{reply: "INLINE-SUMMARY"}
	c := newContextCompactor(bus, appsWithBrain(), llm, discardLog())
	c.nonBlocking = true
	c.hotPathTruncate = true

	if err := c.CompactSession(contextcompact.WithHotPath(context.Background()), sid, "summarize", 2); err != nil {
		t.Fatal(err)
	}
	if n := llm.callCount(); n != 0 {
		t.Fatalf("the agent loop never waits for a summary when the instant fallback is on: %d LLM calls", n)
	}
	if snap := mustSnap(t, bus, sid); snap.ContextCompaction == nil || snap.ContextCompaction.Strategy != "truncate" {
		t.Fatalf("an instant truncation replaces the missing summary: %+v", snap.ContextCompaction)
	}

	sid2 := "ctx8-hotpath-off"
	seedWithApp(t, bus, sid2, "app1", 12)
	c.hotPathTruncate = false
	if err := c.CompactSession(contextcompact.WithHotPath(context.Background()), sid2, "summarize", 2); err != nil {
		t.Fatal(err)
	}
	if n := llm.callCount(); n != 1 {
		t.Fatalf("by default the loop keeps the full summary, facts preserved: %d LLM calls", n)
	}

	sid3 := "ctx8-user-compact"
	seedWithApp(t, bus, sid3, "app1", 12)
	c.hotPathTruncate = true
	if err := c.CompactSession(context.Background(), sid3, "summarize", 2); err != nil {
		t.Fatal(err)
	}
	if n := llm.callCount(); n != 2 {
		t.Fatalf("a compaction asked outside the loop still gets the real summary: %d LLM calls", n)
	}
}

func TestCTX8_TruncatedMessagesComeBackFromTheLog(t *testing.T) {
	bus := newCompactorTestBus(t)
	sid := "ctx8-recover"
	seedWithApp(t, bus, sid, "app1", 12)
	llm := &fakeLLM{reply: "RECOVERED-SUMMARY"}
	c := newContextCompactor(bus, appsWithBrain(), llm, discardLog())
	c.nonBlocking = true
	c.hotPathTruncate = true
	m := newSummaryMaintainer(bus, c, llm, discardLog())

	if err := c.CompactSession(contextcompact.WithHotPath(context.Background()), sid, "summarize", 2); err != nil {
		t.Fatal(err)
	}
	cc := mustSnap(t, bus, sid).ContextCompaction
	if cc == nil || !cc.Recover || cc.SummarizedUpTo() != 0 {
		t.Fatalf("an instant truncation marks its messages as waiting for a summary: %+v", cc)
	}
	cut := cc.CutoffSeq

	m.prepare(sid)
	after := mustSnap(t, bus, sid).ContextCompaction
	if after == nil || after.Recover || after.Strategy != "summarize" || after.CutoffSeq != cut || after.SummarizedUpTo() != cut {
		t.Fatalf("the maintainer summarizes the truncated messages read back from the log: %+v", after)
	}
	if !strings.Contains(after.Summary, "RECOVERED-SUMMARY") {
		t.Fatalf("the view now carries the real summary: %q", after.Summary)
	}
}

func TestCTX8_CompactionKeepsTheRunningInstruction(t *testing.T) {
	for _, strategy := range []string{"summarize", "truncate"} {
		bus := newCompactorTestBus(t)
		sid := "ctx8-instruction-" + strategy
		seedWithApp(t, bus, sid, "app1", 4)
		ctx := context.Background()
		userSeq, err := bus.AppendDurable(ctx, sessionstore.Event{
			Type: sessionstore.EventUserMessage, SessionID: sid, AppID: "app1",
			Message: &sessionstore.MessagePayload{Role: "user", Content: "the instruction of the running turn"},
		})
		if err != nil {
			t.Fatal(err)
		}
		var seqs []uint64
		for i := 0; i < 10; i++ {
			seq, err := bus.AppendDurable(ctx, sessionstore.Event{
				Type: sessionstore.EventAssistantMessage, SessionID: sid, AppID: "app1",
				Message: &sessionstore.MessagePayload{Role: "assistant", Content: "step"},
			})
			if err != nil {
				t.Fatal(err)
			}
			seqs = append(seqs, seq)
		}
		for _, seq := range append(seqs, userSeq) {
			if _, err := bus.AppendDurable(ctx, sessionstore.Event{
				Type: sessionstore.EventMessageTokens, SessionID: sid,
				MsgTokens: &sessionstore.MessageTokensPayload{Seq: seq, Tokens: ctx8MessageTokens},
			}); err != nil {
				t.Fatal(err)
			}
		}
		c := newContextCompactor(bus, appsWithBrain(), &fakeLLM{reply: "S"}, discardLog())
		if err := c.CompactSession(ctx, sid, strategy, 2); err != nil {
			t.Fatal(err)
		}
		cc := mustSnap(t, bus, sid).ContextCompaction
		if cc == nil {
			t.Fatalf("%s: nothing compacted", strategy)
		}
		if cc.CutoffSeq >= userSeq {
			t.Fatalf("%s: the cutoff %d passed the running turn's instruction %d", strategy, cc.CutoffSeq, userSeq)
		}
	}
}
