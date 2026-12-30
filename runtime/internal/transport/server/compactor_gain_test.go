package server

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/appmgr"
	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
	"github.com/tidert/tidert/runtime/internal/application/contextcompact"
	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
)

type gainCase struct {
	bus *sessionstore.Bus
	sid string
	llm *fakeLLM
	c   *contextCompactor
	mu  sync.Mutex
	ev  []sessionstore.ContextCompactPayload
}

// newGainCase is a session of 12 messages of 1,000 tokens in a window of 20,000.
func newGainCase(t *testing.T, reply string) *gainCase {
	t.Helper()
	g := &gainCase{bus: newCompactorTestBus(t), sid: "gain", llm: &fakeLLM{reply: reply}}
	text := strings.Repeat("hello ", 1000)
	for i := range 12 {
		role, kind := "user", sessionstore.EventUserMessage
		if i%2 == 1 {
			role, kind = "assistant", sessionstore.EventAssistantMessage
		}
		g.add(t, sessionstore.Event{Type: kind, Message: &sessionstore.MessagePayload{Role: role, Content: text}})
	}
	sub, err := g.bus.Subscribe(g.sid, func(ev sessionstore.Event) {
		if ev.Type == sessionstore.EventContextCompacted {
			g.mu.Lock()
			defer g.mu.Unlock()
			g.ev = append(g.ev, *ev.CtxCompact)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sub.Cancel)
	apps := &fakeApps{app: &appmgr.RuntimeApp{Definition: &schema.AppDefinition{
		Agents: []schema.Agent{{Brain: schema.Brain{Provider: "fake", Model: "gpt-4o", Context: &schema.ContextConfig{MaxTokens: 20_000, CompressionTrigger: 0.7}}}},
	}}}
	g.c = newContextCompactor(g.bus, apps, g.llm, discardLog())
	g.c.nonBlocking = true
	return g
}

func (g *gainCase) add(t *testing.T, ev sessionstore.Event) uint64 {
	t.Helper()
	ev.SessionID, ev.AppID, ev.UserID = g.sid, "app1", "u"
	seq, err := g.bus.AppendDurable(context.Background(), ev)
	if err != nil {
		t.Fatal(err)
	}
	return seq
}

// events are the compactions recorded since the last call.
func (g *gainCase) events() []sessionstore.ContextCompactPayload {
	time.Sleep(100 * time.Millisecond)
	g.mu.Lock()
	defer g.mu.Unlock()
	out := g.ev
	g.ev = nil
	return out
}

func byItself(hot bool, measured int) context.Context {
	ctx := context.Background()
	reason := contextcompact.CauseThresholdAtRest
	if hot {
		ctx, reason = contextcompact.WithHotPath(ctx), contextcompact.CauseThreshold
	}
	return contextcompact.WithCause(ctx, contextcompact.Cause{Reason: reason, Measured: measured, Trigger: 11_000, Limit: 15_904})
}

// A summary prepared too early covers one message: applied, it frees nothing and the next turn compacts again.
func TestCompactionGain_APreparedSummaryThatFreesTooLittleIsNotApplied(t *testing.T) {
	g := newGainCase(t, "SUMMARY")
	first := mustSnap(t, g.bus, g.sid).Messages[0].Seq
	injectPrepared(t, g.bus, g.sid, strings.Repeat("recap ", 990), first)
	if err := g.c.CompactSession(byItself(true, 12_000), g.sid, "summarize", 2); err != nil {
		t.Fatal(err)
	}
	ev := g.events()
	if snap := mustSnap(t, g.bus, g.sid); snap.ContextCompaction != nil || snap.CompactionInflight || len(ev) != 0 || g.llm.callCount() != 0 {
		t.Fatalf("while the request fits, a turn neither waits nor loses messages for nothing: %+v, %d events, %d calls", snap.ContextCompaction, len(ev), g.llm.callCount())
	}
	if err := g.c.CompactSession(byItself(true, 16_000), g.sid, "summarize", 2); err != nil {
		t.Fatal(err)
	}
	ev = g.events()
	if len(ev) != 1 || ev[0].TokensFreed < 1_590 || g.llm.callCount() > 2 {
		t.Fatalf("once the request no longer fits, a compaction that frees enough is made, in two calls at most: %+v, %d calls", ev, g.llm.callCount())
	}
	if e := ev[0]; e.Reason != "threshold" || e.MeasuredTokens != 16_000 || e.TriggerTokens != 11_000 || e.LimitTokens != 15_904 {
		t.Fatalf("the compaction says why it fired and on which sizes: %+v", e)
	}
}

func TestCompactionGain_NothingIsSummarizedWhenThereIsNothingToGain(t *testing.T) {
	g := newGainCase(t, "SUMMARY")
	g.add(t, sessionstore.Event{Type: sessionstore.EventContextCompacted, CtxCompact: &sessionstore.ContextCompactPayload{
		CutoffSeq: mustSnap(t, g.bus, g.sid).Messages[10].Seq, Summary: "earlier", Strategy: "summarize"}})
	g.add(t, sessionstore.Event{Type: sessionstore.EventUserMessage, Message: &sessionstore.MessagePayload{Role: "user", Content: strings.Repeat("big ", 13_000)}})
	g.events()
	for range 5 {
		if err := g.c.CompactSession(byItself(false, 14_500), g.sid, "summarize", 2); err != nil {
			t.Fatal(err)
		}
	}
	if ev := g.events(); g.llm.callCount() != 0 || len(ev) != 0 {
		t.Fatalf("the context is one large message: %d summary calls, events %+v", g.llm.callCount(), ev)
	}
}

// A recap as long as what it replaces takes messages out of the context and frees nothing.
func TestCompactionGain_ARecapAsLargeAsWhatItReplacesIsNotApplied(t *testing.T) {
	g := newGainCase(t, strings.Repeat("word ", 14_000))
	ctx := contextcompact.WithCause(context.Background(), contextcompact.Cause{Reason: contextcompact.CauseRequested})
	if err := g.c.CompactSession(ctx, g.sid, "summarize", 2); err != nil {
		t.Fatal(err)
	}
	snap := mustSnap(t, g.bus, g.sid)
	if snap.ContextCompaction != nil || snap.CompactionInflight || len(snap.Messages) != 12 {
		t.Fatalf("no message leaves the context: %+v, %d messages", snap.ContextCompaction, len(snap.Messages))
	}
	if ev := g.events(); len(ev) != 1 || ev[0].Strategy != contextcompact.OutcomeUnapplied || ev[0].Reason != contextcompact.CauseRequested || ev[0].CutoffSeq != 0 {
		t.Fatalf("the announced compaction is closed as not applied: %+v", ev)
	}
}

// The passages recalled beside the messages leave with them: short messages that carry long recalls are worth a compaction.
func TestCompactionGain_TheRecallsBesideTheMessagesWeighToo(t *testing.T) {
	g := &gainCase{bus: newCompactorTestBus(t), sid: "recalls", llm: &fakeLLM{reply: "SUMMARY"}}
	block := strings.Repeat("recalled ", 1000)
	for i := range 12 {
		role, kind := "user", sessionstore.EventUserMessage
		if i%2 == 1 {
			role, kind = "assistant", sessionstore.EventAssistantMessage
		}
		seq := g.add(t, sessionstore.Event{Type: kind, Message: &sessionstore.MessagePayload{Role: role, Content: "a short message"}})
		g.add(t, sessionstore.Event{Type: sessionstore.EventContextRecalled, Recall: &sessionstore.RecallPayload{TargetSeq: seq, Text: block}})
	}
	apps := &fakeApps{app: &appmgr.RuntimeApp{Definition: &schema.AppDefinition{
		Agents: []schema.Agent{{Brain: schema.Brain{Provider: "fake", Model: "gpt-4o", Context: &schema.ContextConfig{MaxTokens: 20_000, CompressionTrigger: 0.7}}}},
	}}}
	g.c = newContextCompactor(g.bus, apps, g.llm, discardLog())
	if err := g.c.CompactSession(byItself(true, 12_200), g.sid, "summarize", 2); err != nil {
		t.Fatal(err)
	}
	snap := mustSnap(t, g.bus, g.sid)
	if snap.ContextCompaction == nil || snap.ContextCompaction.CutoffSeq == 0 {
		t.Fatal("12,000 tokens of recalls fill the context and nothing was compacted")
	}
}

// A message sent right after a long answer finds the compaction of the last turn still running. A request that does not
// fit waits for it: otherwise the engine takes messages out of the request and nothing sums them up.
func TestCompactionGain_ARequestThatDoesNotFitWaitsForTheRunningCompaction(t *testing.T) {
	for _, tc := range []struct {
		name     string
		measured int
		waits    bool
	}{{"over the limit", 16_000, true}, {"over the compaction point only", 12_200, false}} {
		t.Run(tc.name, func(t *testing.T) {
			g := newGainCase(t, "SUMMARY")
			g.llm.sleep = 400 * time.Millisecond
			ended := make(chan error, 1)
			go func() { ended <- g.c.CompactSession(byItself(false, 15_000), g.sid, "summarize", 2) }()
			for g.llm.callCount() == 0 {
				time.Sleep(time.Millisecond)
			}
			start := time.Now()
			if err := g.c.CompactSession(byItself(true, tc.measured), g.sid, "summarize", 2); err != nil {
				t.Fatal(err)
			}
			compacted := mustSnap(t, g.bus, g.sid).ContextCompaction != nil
			if compacted != tc.waits {
				t.Fatalf("after %v the context is compacted: %v, want %v", time.Since(start), compacted, tc.waits)
			}
			if err := <-ended; err != nil {
				t.Fatal(err)
			}
			if n := g.llm.callCount(); n != 1 {
				t.Fatalf("%d summaries written, want 1", n)
			}
		})
	}
}

// The summary tree can be blocks behind the conversation while the background's summary is up to date. A cut of the tree
// that leaves the context near its compaction point gives way to that summary, and the turn is not left waiting.
func TestCompactionGain_ATreeTooFarBehindGivesWayToTheNewerPreparedSummary(t *testing.T) {
	g := newGainCase(t, "SUMMARY FROM THE MODEL")
	g.sid = "tree-behind"
	say := func(from, to int) {
		for i := from; i <= to; i++ {
			role, kind := "user", sessionstore.EventUserMessage
			if i%2 == 0 {
				role, kind = "assistant", sessionstore.EventAssistantMessage
			}
			g.add(t, sessionstore.Event{Type: kind, Message: &sessionstore.MessagePayload{Role: role, Content: strings.Repeat("hello ", 210)}})
		}
	}
	say(1, 30)
	tree := newTreeBuilder(g.bus, (&fakeSpanSummarizer{}).fn, discardLog(), treeTestSettings(), 1)
	defer tree.Stop()
	tree.Touch(g.sid, "")
	waitTree(t, g.bus, g.sid, 1)
	say(31, 70)
	g.c.tree, g.c.treeShare = tree, 0.3

	msgs := mustSnap(t, g.bus, g.sid).Messages
	if err := g.c.CompactSession(byItself(true, 14_800), g.sid, "summarize", 2); err != nil {
		t.Fatal(err)
	}
	if cc := mustSnap(t, g.bus, g.sid).ContextCompaction; cc != nil {
		t.Fatalf("the tree covers 20 messages of 70 and nothing newer is ready: the turn goes on as it is, got a cut at %d", cc.CutoffSeq)
	}

	newer := msgs[53].Seq
	injectPrepared(t, g.bus, g.sid, contextcompact.FrameSummary("what the first 54 messages said"), newer)
	if err := g.c.CompactSession(byItself(true, 14_800), g.sid, "summarize", 2); err != nil {
		t.Fatal(err)
	}
	cc := mustSnap(t, g.bus, g.sid).ContextCompaction
	if cc == nil {
		t.Fatal("a summary of 54 messages of 70 is ready and the context stays over its compaction point")
	}
	if cc.CutoffSeq != newer || !strings.Contains(cc.Summary, "what the first 54 messages said") {
		t.Fatalf("the newer summary is the one applied: cut at %d, want %d", cc.CutoffSeq, newer)
	}
	if n := g.llm.callCount(); n != 0 {
		t.Fatalf("the summary was ready, %d model calls", n)
	}
}
