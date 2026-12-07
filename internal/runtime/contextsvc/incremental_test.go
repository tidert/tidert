package contextsvc

import (
	"context"
	"testing"
)

type countingCounter struct {
	calls   int
	texts   int
	perRune bool
}

func (c *countingCounter) CountTotal(_ context.Context, texts []string, _, _ string, _ Auth) (int, error) {
	c.calls++
	n := 0
	for _, t := range texts {
		c.texts++
		n += len([]rune(t))
	}
	return n, nil
}

func (c *countingCounter) CountEach(_ context.Context, texts []string, _, _ string, _ Auth) ([]int, error) {
	c.calls++
	out := make([]int, len(texts))
	for i, t := range texts {
		c.texts++
		out[i] = len([]rune(t))
	}
	return out, nil
}

type staticView struct{ v View }

func (s *staticView) ContextView(string) (View, bool) { return s.v, true }

// The point of the whole design: a long session must cost the message that
// just arrived, not the session.
func TestRecompute_OnlyCountsWhatHasNoCountYet(t *testing.T) {
	msgs := make([]Msg, 500)
	for i := range msgs {
		msgs[i] = Msg{Seq: uint64(i + 1), Text: "already counted", Tokens: 3, Model: "m1"}
	}
	msgs = append(msgs, Msg{Seq: 501, Text: "brand new"})

	c := &countingCounter{}
	var got Result
	b := NewBackground(c, &staticView{v: View{
		System: []string{"sys"}, Tools: []string{"tool"},
		Messages: msgs, Model: "m1",
	}}, func(r Result) { got = r })

	b.Recompute("s1")

	// system + tools in one call, then the single uncounted message.
	if c.texts != 3 {
		t.Fatalf("tokenised %d texts, want 3 (sys, tools, one new message)", c.texts)
	}
	if len(got.Counted) != 1 || got.Counted[0].Seq != 501 {
		t.Fatalf("counted: %+v", got.Counted)
	}
	// 500 × 3 already known, plus the new one.
	if got.Messages != 500*3+len([]rune("brand new")) {
		t.Fatalf("message total: %d", got.Messages)
	}
}

func TestRecompute_RecountsWhenTheVocabularyChanges(t *testing.T) {
	c := &countingCounter{}
	b := NewBackground(c, &staticView{v: View{
		Messages: []Msg{{Seq: 1, Text: "hello", Tokens: 99, Model: "old-model"}},
		Model:    "new-model",
	}}, func(Result) {})

	b.Recompute("s1")

	// A count from another vocabulary is worthless and must be redone.
	if c.texts != 1 {
		t.Fatalf("tokenised %d texts, want 1", c.texts)
	}
}

func TestRecompute_NothingToDoCostsNothing(t *testing.T) {
	c := &countingCounter{}
	var got Result
	b := NewBackground(c, &staticView{v: View{
		Messages: []Msg{{Seq: 1, Text: "hello", Tokens: 5, Model: "m1"}},
		Model:    "m1",
	}}, func(r Result) { got = r })

	b.Recompute("s1")

	if c.texts != 0 {
		t.Fatalf("a fully counted session must tokenise nothing, got %d", c.texts)
	}
	if got.Total != 5 || len(got.Counted) != 0 {
		t.Fatalf("total %d, counted %+v", got.Total, got.Counted)
	}
}

// The system prompt and the tool schemas repeat across every session of an app
// and between two turns of one session. Counting them once is what makes a
// million agents affordable.
func TestRecompute_FixedSectionsAreCountedOnce(t *testing.T) {
	c := &countingCounter{}
	view := &staticView{v: View{
		System:   []string{"a long system prompt"},
		Tools:    []string{"tool schema one", "tool schema two"},
		Messages: []Msg{{Seq: 1, Text: "hello"}},
		Model:    "m1",
	}}
	b := NewBackground(c, view, func(Result) {})

	b.Recompute("s1")
	first := c.texts
	if first != 4 {
		t.Fatalf("first pass tokenised %d texts, want 4", first)
	}

	// Same session again, with the message now counted: nothing left to ask.
	view.v.Messages[0].Tokens = 5
	view.v.Messages[0].Model = "m1"
	b.Recompute("s1")
	if c.texts != first {
		t.Fatalf("second pass tokenised %d more texts, want 0", c.texts-first)
	}

	// A different session of the same app shares the prompt and the schemas.
	other := &staticView{v: View{
		System:   []string{"a long system prompt"},
		Tools:    []string{"tool schema one", "tool schema two"},
		Messages: []Msg{{Seq: 1, Text: "a different question"}},
		Model:    "m1",
	}}
	b2 := NewBackground(c, other, func(Result) {})
	b2.cache = b.cache
	b2.Recompute("s2")
	if c.texts != first+1 {
		t.Fatalf("a second session cost %d texts, want 1 (its own message)", c.texts-first)
	}
}

func TestRecompute_DynamicSectionOnlyCostsWhatChanged(t *testing.T) {
	c := &countingCounter{}
	view := &staticView{v: View{
		System:   []string{"stable preamble", "the time is 10:00"},
		Messages: []Msg{{Seq: 1, Text: "hi", Tokens: 2, Model: "m1"}},
		Model:    "m1",
	}}
	b := NewBackground(c, view, func(Result) {})
	b.Recompute("s1")
	first := c.texts

	// Only the volatile section changes.
	view.v.System[1] = "the time is 10:01"
	b.Recompute("s1")

	if c.texts != first+1 {
		t.Fatalf("a changed section cost %d texts, want 1", c.texts-first)
	}
}

// A model change voids every count. Redoing a very long session in one go
// would be the spike this design exists to avoid.
func TestRecompute_ModelChangeIsSpreadOverPasses(t *testing.T) {
	msgs := make([]Msg, 200)
	for i := range msgs {
		msgs[i] = Msg{Seq: uint64(i + 1), Text: "some text here", Tokens: 4, Model: "old"}
	}
	c := &countingCounter{}
	view := &staticView{v: View{Messages: msgs, Model: "new"}}
	var last Result
	published := 0
	b := NewBackground(c, view, func(r Result) { last = r; published++ })

	b.Recompute("s1")

	if c.texts != maxCountPerPass {
		t.Fatalf("one pass tokenised %d texts, want %d", c.texts, maxCountPerPass)
	}
	if published != 0 {
		t.Fatal("messages still waiting: no total may publish until every message is exactly counted")
	}

	for i := 0; i < 10 && published == 0; i++ {
		b.Recompute("s1")
	}
	if published == 0 {
		t.Fatal("catch-up never finished within 10 extra passes")
	}
	if !last.Exact {
		t.Fatal("once published, the total must be exact")
	}
	if last.Total <= 0 {
		t.Fatalf("final total must not be blank: %d", last.Total)
	}
	if len(last.Counted) == 0 {
		t.Fatal("final pass must have counted at least the remaining messages")
	}
}

func TestRecompute_SaysExactOnceEverythingIsCounted(t *testing.T) {
	c := &countingCounter{}
	view := &staticView{v: View{
		Messages: []Msg{{Seq: 1, Text: "hi", Tokens: 2, Model: "m1"}},
		Model:    "m1",
	}}
	var last Result
	b := NewBackground(c, view, func(r Result) { last = r })
	b.Recompute("s1")
	if !last.Exact {
		t.Fatal("a fully counted session is exact")
	}
}
