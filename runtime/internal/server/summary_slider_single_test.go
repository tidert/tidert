package server

import (
	"strings"
	"testing"
)

func TestSlider_ARangeOfOneMessageDoesNotStopLaterSegments(t *testing.T) {
	t.Setenv("FLUXRT_CONTEXT_SLIDE_ESTIMATE_MS", "1")
	bus := newCompactorTestBus(t)
	sid := "slide-single"
	llm := &fakeLLM{reply: "SEGMENT-SUMMARY"}
	c := newContextCompactor(bus, appsWithBrain(), llm, discardLog())
	c.modelWindow = func(string) int { return 8000 }
	c.nonBlocking = true
	c.slide = true
	s := newSummarySlider(bus, c, llm, discardLog(), 4)
	defer s.Stop()
	text := strings.Repeat("word ", 160)
	for i := 0; i < 30; i++ {
		e6Append(t, bus, sid, "user", text)
	}
	s.Touch(sid, "")
	waitSlide(t, "a first segment", func() bool { return len(mustSnap(t, bus, sid).SummarySegments) == 1 })
	first := mustSnap(t, bus, sid).SummarySegments[0].ToSeq
	for i := 0; i < 10; i++ {
		last := e6Append(t, bus, sid, "user", text)
		s.Touch(sid, "")
		s.wg.Wait()
		_ = last
	}
	last := mustSnap(t, bus, sid).Messages
	want := last[len(last)-2].Seq
	caughtUp := func() bool {
		segs := mustSnap(t, bus, sid).SummarySegments
		got := segs[len(segs)-1].ToSeq
		return got > first && got >= want-4
	}
	waitSlide(t, "later segments reaching the end of the session", func() bool {
		if caughtUp() {
			return true
		}
		s.Touch(sid, "")
		s.wg.Wait()
		return caughtUp()
	})
}
