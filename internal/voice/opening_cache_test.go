package voice

import (
	"context"
	"testing"
	"time"
)

func TestOpeningCache_SurvivesARestart(t *testing.T) {
	dir := t.TempDir()
	key := OpeningKey("realtime", "m", "v", "16000", "Bonjour")
	NewOpeningCache(dir, 0).persist(key, []int16{1, 2, 3})
	pcm, ok := NewOpeningCache(dir, 0).Load(key)
	if !ok || len(pcm) != 3 || pcm[2] != 3 {
		t.Fatalf("want the stored audio back after a restart, got %v %v", pcm, ok)
	}
	if _, ok := NewOpeningCache(dir, 0).Load(OpeningKey("realtime", "m", "v", "16000", "Bonsoir")); ok {
		t.Fatal("another text must not hit the cache")
	}
}

func TestOpeningCache_KeepsABoundedNumberOfFiles(t *testing.T) {
	dir := t.TempDir()
	c := NewOpeningCache(dir, 2)
	for _, k := range []string{"a", "b", "c"} {
		c.persist(k, []int16{1})
		time.Sleep(5 * time.Millisecond)
	}
	fresh := NewOpeningCache(dir, 2)
	if _, ok := fresh.Load("a"); ok {
		t.Fatal("the oldest opening should have been dropped")
	}
	if _, ok := fresh.Load("c"); !ok {
		t.Fatal("the newest opening must be kept")
	}
}

type stubOpeningSession struct {
	said, noted, recorded string
	out                   chan Frame
	events                chan Event
	audio                 chan Frame
}

func (s *stubOpeningSession) Audio() chan<- Frame  { return s.audio }
func (s *stubOpeningSession) Commit()              {}
func (s *stubOpeningSession) Out() <-chan Frame    { return s.out }
func (s *stubOpeningSession) Events() <-chan Event { return s.events }
func (s *stubOpeningSession) Cancel()              {}
func (s *stubOpeningSession) Close() error         { return nil }
func (s *stubOpeningSession) Say(text string)      { s.said = text }
func (s *stubOpeningSession) NoteSaid(text string) { s.noted = text }
func (s *stubOpeningSession) SayRecorded(text string, done func([]int16)) {
	s.recorded = text
	done([]int16{7, 7, 7})
}

type stubOpeningEngine struct{ sess *stubOpeningSession }

func (e stubOpeningEngine) Session(context.Context, SessionOpts) (Session, error) { return e.sess, nil }

type stubCall struct {
	in  chan Frame
	out chan Frame
}

func (c *stubCall) ID() string        { return "c" }
func (c *stubCall) Caller() string    { return "" }
func (c *stubCall) In() <-chan Frame  { return c.in }
func (c *stubCall) Out() chan<- Frame { return c.out }
func (c *stubCall) Hangup() error     { return nil }

func runOpening(t *testing.T, cache *OpeningCache, key string) (*stubOpeningSession, *stubCall) {
	t.Helper()
	sess := &stubOpeningSession{out: make(chan Frame), events: make(chan Event), audio: make(chan Frame, 8)}
	call := &stubCall{in: make(chan Frame), out: make(chan Frame, 64)}
	close(call.in)
	o := NewOrchestrator(stubOpeningEngine{sess})
	o.Openings = cache
	if err := o.Handle(context.Background(), call, SessionOpts{SampleRate: 16000, Opening: "Bonjour", OpeningKey: key}); err != nil {
		t.Fatal(err)
	}
	return sess, call
}

func TestOrchestrator_RecordsTheOpeningOnceThenPlaysItInstantly(t *testing.T) {
	cache := NewOpeningCache("", 0)
	first, _ := runOpening(t, cache, "k")
	if first.recorded != "Bonjour" || first.noted != "" {
		t.Fatalf("first call should speak and record the opening, got %+v", first)
	}
	second, call := runOpening(t, cache, "k")
	if second.recorded != "" || second.said != "" || second.noted != "Bonjour" {
		t.Fatalf("second call should play the recording and only note the opening, got %+v", second)
	}
	deadline := time.After(time.Second)
	select {
	case f := <-call.out:
		if len(f.Samples) != 3 {
			t.Fatalf("want the cached audio played, got %v", f.Samples)
		}
	case <-deadline:
		t.Fatal("the cached opening was not played")
	}
}

func TestOrchestrator_NoKeyMeansNoCache(t *testing.T) {
	sess, _ := runOpening(t, NewOpeningCache("", 0), "")
	if sess.said != "Bonjour" || sess.recorded != "" {
		t.Fatalf("a personalised opening must be spoken live, got %+v", sess)
	}
}

type greetingSession struct {
	stubOpeningSession
	greeted string
}

func (g *greetingSession) Greet(usual, _ string) { g.greeted = usual }

func TestOrchestrator_GreetsAReturningCallerPersonally(t *testing.T) {
	sess := &greetingSession{stubOpeningSession: stubOpeningSession{out: make(chan Frame), events: make(chan Event), audio: make(chan Frame, 8)}}
	call := &stubCall{in: make(chan Frame), out: make(chan Frame, 8)}
	close(call.in)
	o := NewOrchestrator(greetEngine{sess})
	o.Openings = NewOpeningCache("", 0)
	if err := o.Handle(context.Background(), call, SessionOpts{SampleRate: 16000, Opening: "Bonjour", Personal: true}); err != nil {
		t.Fatal(err)
	}
	if sess.greeted != "Bonjour" || sess.said != "" || sess.recorded != "" {
		t.Fatalf("a returning caller gets a personal greeting, got %+v", sess)
	}
}

type greetEngine struct{ sess *greetingSession }

func (e greetEngine) Session(context.Context, SessionOpts) (Session, error) { return e.sess, nil }
