package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/contextcompact"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

func waitSlide(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestSlider_SegmentsCoverTruncatedHistoryWithoutBlocking(t *testing.T) {
	t.Setenv("FLUXRT_CONTEXT_SLIDE_ESTIMATE_MS", "1")
	bus := newCompactorTestBus(t)
	sid := "slide-1"
	seedWithApp(t, bus, sid, "app1", 12)
	llm := &fakeLLM{reply: "SEGMENT-SUMMARY"}
	c := newContextCompactor(bus, appsWithBrain(), llm, discardLog())
	c.nonBlocking = true
	c.slide = true
	c.slideKeep = 0.75
	s := newSummarySlider(bus, c, llm, discardLog(), 4)
	defer s.Stop()
	c.prepare = s.Touch

	s.Touch(sid, "")
	waitSlide(t, "a segment summary in the log", func() bool { return len(mustSnap(t, bus, sid).SummarySegments) > 0 })
	seg := mustSnap(t, bus, sid).SummarySegments[0]
	if seg.FromSeq != 0 || seg.ToSeq == 0 {
		t.Fatalf("the first segment starts at the beginning of the session: %+v", seg)
	}

	calls := llm.callCount()
	start := time.Now()
	if err := c.CompactSession(contextcompact.WithHotPath(context.Background()), sid, "summarize", 2); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("the sliding hot path never waits for a model: %v", took)
	}
	if llm.callCount() < calls {
		t.Fatal("call count went backwards")
	}
	snap := mustSnap(t, bus, sid)
	if snap.ContextCompaction == nil || snap.ContextCompaction.Strategy != "truncate" || !snap.ContextCompaction.Recover {
		t.Fatalf("an instant, recoverable truncation: %+v", snap.ContextCompaction)
	}
	text, upTo := contextcompact.EffectiveSummary(snap)
	if upTo == 0 || !strings.Contains(text, "SEGMENT-SUMMARY") {
		t.Fatalf("segments prepared before the truncation cover it at once: upTo=%d text=%q", upTo, text)
	}
}

func TestSlider_KeepsMoreVerbatimThanTheCascade(t *testing.T) {
	keep := func(slide bool) int {
		bus := newCompactorTestBus(t)
		sid := "slide-keep"
		seedWithApp(t, bus, sid, "app1", 12)
		c := newContextCompactor(bus, appsWithBrain(), &fakeLLM{reply: "S"}, discardLog())
		c.modelWindow = func(string) int { return 2_000_000 }
		c.nonBlocking = true
		c.hotPathTruncate = !slide
		c.slide = slide
		c.slideKeep = 0.75
		if err := c.CompactSession(contextcompact.WithHotPath(context.Background()), sid, "summarize", 2); err != nil {
			t.Fatal(err)
		}
		return len(mustSnap(t, bus, sid).Messages)
	}
	if cascade, slide := keep(false), keep(true); slide <= cascade {
		t.Fatalf("minimal truncation keeps more messages verbatim: slide=%d cascade=%d", slide, cascade)
	}
}

func TestSlider_ConsolidatesSegmentsIntoTheBase(t *testing.T) {
	t.Setenv("FLUXRT_CONTEXT_SLIDE_ESTIMATE_MS", "1")
	bus := newCompactorTestBus(t)
	sid := "slide-merge"
	seedWithApp(t, bus, sid, "app1", 12)
	ctx := context.Background()
	if _, err := bus.AppendDurable(ctx, sessionstore.Event{
		Type: sessionstore.EventContextCompacted, SessionID: sid,
		CtxCompact: &sessionstore.ContextCompactPayload{CutoffSeq: 8, Strategy: "truncate", Recover: true},
	}); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("fact ", 5000)
	if _, err := bus.AppendDurable(ctx, sessionstore.Event{
		Type: sessionstore.EventContextSegmentSummarized, SessionID: sid,
		CtxSummary: &sessionstore.ContextSummaryPayload{FromSeq: 0, CoversSeq: 8, Summary: long},
	}); err != nil {
		t.Fatal(err)
	}
	c := newContextCompactor(bus, appsWithBrain(), &fakeLLM{reply: "MERGED"}, discardLog())
	s := newSummarySlider(bus, c, &fakeLLM{reply: "MERGED"}, discardLog(), 2)
	defer s.Stop()
	s.consolidate(sid)
	waitSlide(t, "the consolidated base", func() bool {
		cc := mustSnap(t, bus, sid).ContextCompaction
		return cc != nil && cc.SummarizedUpTo() == 8
	})
	snap := mustSnap(t, bus, sid)
	if !strings.Contains(snap.ContextCompaction.Summary, "MERGED") || len(snap.SummarySegments) != 0 {
		t.Fatalf("the merged base replaces the segments it covers: %+v segments=%d", snap.ContextCompaction, len(snap.SummarySegments))
	}
	if snap.ContextCompaction.Strategy != "summarize" || snap.ContextCompaction.Recover {
		t.Fatalf("nothing is missing once the base reaches the cutoff: %+v", snap.ContextCompaction)
	}
}
