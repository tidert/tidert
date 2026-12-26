package live

import (
	"context"
	"encoding/json"
	"math"
	"sync"
	"testing"
	"time"
)

func TestRegistrySeesACallFromItsStartToItsEnd(t *testing.T) {
	r := NewRegistry()
	start := time.Now().Add(-3 * time.Second)
	a := r.Begin(Call{SessionID: "s1", UserID: "u1", AppID: "support", Model: "m", Started: start})
	b := r.Begin(Call{SessionID: "s1::agent::w", UserID: "u1", Model: "m2"})
	c := r.Begin(Call{UserID: "u2"})
	if r.Open() != 3 {
		t.Fatalf("open = %d, want 3", r.Open())
	}
	p := BuildPart("i1", time.Now(), r, NewWindow(), 10)
	if p.RunningCalls != 3 || p.RunningSessions != 1 {
		t.Fatalf("running calls %d sessions %d, want 3 and 1", p.RunningCalls, p.RunningSessions)
	}
	got := p.Running[0]
	if got.SessionID != "s1" || got.Calls != 2 || got.UserID != "u1" || got.AppID != "support" || got.Model != "m" || !got.Since.Equal(start.UTC()) {
		t.Fatalf("running session = %+v", got)
	}
	r.End(a)
	r.End(b)
	r.End(c)
	r.End(c)
	r.End(0)
	if r.Open() != 0 {
		t.Fatalf("open after end = %d, want 0", r.Open())
	}
}

func TestRegistryHoldsUnderConcurrentCalls(t *testing.T) {
	r := NewRegistry()
	var wg sync.WaitGroup
	for g := 0; g < 32; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 2000; i++ {
				id := r.Begin(Call{SessionID: "s"})
				if i%50 == 0 {
					r.Visit(func(Call) {})
				}
				r.End(id)
			}
		}()
	}
	wg.Wait()
	if r.Open() != 0 {
		t.Fatalf("open = %d after every call ended", r.Open())
	}
	n := 0
	r.Visit(func(Call) { n++ })
	if n != 0 {
		t.Fatalf("visited %d calls after every call ended", n)
	}
}

func TestANilRegistryCostsNothingAndDoesNotPanic(t *testing.T) {
	var r *Registry
	r.End(r.Begin(Call{SessionID: "x"}))
	r.Visit(func(Call) { t.Fatal("visited a call of a nil registry") })
}

func TestWindowCountsTheLastMinuteOnly(t *testing.T) {
	w := NewWindow()
	now := time.Now()
	w.Add(Done{At: now.Add(-2 * time.Minute), SessionID: "old", Tokens: 100, CostUSD: 9})
	w.Add(Done{At: now.Add(-10 * time.Second), SessionID: "s1", UserID: "u1", Tokens: 10, CostUSD: 0.5, LatencyMS: 100})
	w.Add(Done{At: now.Add(-5 * time.Second), SessionID: "s1", UserID: "u1", Tokens: 5, CostUSD: 0.25, LatencyMS: 300, Error: true})
	w.Add(Done{At: now, SessionID: "s2", UserID: "u2", Tokens: 1, LatencyMS: 200, CacheHit: true, Failover: true})
	st := w.Stats(now, 60)
	if st.Requests != 3 || st.Tokens != 16 || math.Abs(st.CostUSD-0.75) > 1e-9 || st.Errors != 1 || st.CacheHits != 1 || st.Failover != 1 {
		t.Fatalf("stats = %+v", st)
	}
	if avg, ok := st.Average(); !ok || math.Abs(avg-200) > 1e-9 {
		t.Fatalf("average = %v", avg)
	}
	if st.LastEvent.UnixNano() != now.UnixNano() {
		t.Fatalf("last event = %v, want %v", st.LastEvent, now)
	}
}

func TestPercentilesStayWithinTwoPercent(t *testing.T) {
	w := NewWindow()
	now := time.Now()
	for i := 1; i <= 1000; i++ {
		w.Add(Done{At: now, SessionID: "s", LatencyMS: float64(i)})
	}
	st := w.Stats(now, 60)
	for _, c := range []struct{ q, want float64 }{{0.5, 500}, {0.95, 950}, {0.99, 990}} {
		got, ok := st.Percentile(c.q)
		if !ok || math.Abs(got-c.want)/c.want > 0.02 {
			t.Fatalf("p%v = %v, want %v within 2%%", c.q*100, got, c.want)
		}
	}
	for _, ms := range []float64{0.05, 3, 47.5, 1234, 98765} {
		got := histValue(histIndex(ms))
		if math.Abs(got-ms)/ms > 0.02 {
			t.Fatalf("%v ms is shown as %v", ms, got)
		}
	}
}

func TestWindowFoldsSubAgentsIntoTheirConversation(t *testing.T) {
	w := NewWindow()
	now := time.Now()
	w.Add(Done{At: now.Add(-20 * time.Second), SessionID: "conv", UserID: "u1", AppID: "support", Model: "big", Tokens: 10, CostUSD: 1})
	w.Add(Done{At: now.Add(-10 * time.Second), SessionID: "conv::agent::writer", UserID: "u1", AppID: "support", Model: "small", Tokens: 5, CostUSD: 0.5, Error: true})
	w.Add(Done{At: now, SessionID: "conv::agent::reader", UserID: "u1", Model: "small"})
	sessions, capped := w.Sessions(now, 300)
	if capped || len(sessions) != 1 {
		t.Fatalf("sessions = %+v capped %v", sessions, capped)
	}
	s := sessions[0]
	if s.ID != "conv" || s.Calls != 3 || s.Agents != 3 || s.Tokens != 15 || s.Errors != 1 || s.Model != "big" || s.AppID != "support" || !s.Last.Equal(now) {
		t.Fatalf("session = %+v", s)
	}
}

func TestAConversationQuietForFiveMinutesLeavesTheList(t *testing.T) {
	w := NewWindow()
	now := time.Now()
	w.Add(Done{At: now.Add(-301 * time.Second), SessionID: "gone"})
	w.Add(Done{At: now.Add(-299 * time.Second), SessionID: "kept"})
	sessions, _ := w.Sessions(now, 300)
	if len(sessions) != 1 || sessions[0].ID != "kept" {
		t.Fatalf("sessions = %+v", sessions)
	}
}

func TestMergeShowsAConversationWhoseFirstCallIsStillRunning(t *testing.T) {
	r := NewRegistry()
	w := NewWindow()
	now := time.Now()
	w.Add(Done{At: now.Add(-30 * time.Second), SessionID: "done", UserID: "u1", Tokens: 3})
	r.Begin(Call{SessionID: "new", UserID: "u2", AppID: "bot", Model: "m", Started: now.Add(-40 * time.Second)})
	v := Merge([]Part{BuildPart("i1", now, r, w, 50)}, 50)
	if v.Working.Total != 2 || !v.Working.Exact || len(v.Working.Items) != 2 {
		t.Fatalf("working = %+v", v.Working)
	}
	first := v.Working.Items[0]
	if first.SessionID != "new" || first.Running != 1 || first.RunningSince == nil || first.Calls != 0 || first.UserID != "u2" {
		t.Fatalf("first = %+v, want the running conversation first", first)
	}
	if v.Stats.RunningNow != 1 || v.Stats.Requests != 1 {
		t.Fatalf("stats = %+v", v.Stats)
	}
}

func TestMergeAddsUpEveryInstance(t *testing.T) {
	now := time.Now()
	wa, wb := NewWindow(), NewWindow()
	wa.Add(Done{At: now, SessionID: "shared", UserID: "u1", Tokens: 10, CostUSD: 1, LatencyMS: 100})
	wb.Add(Done{At: now.Add(-time.Second), SessionID: "shared", UserID: "u1", Tokens: 5, CostUSD: 2, LatencyMS: 300})
	wb.Add(Done{At: now, SessionID: "only-b", UserID: "u2", LatencyMS: 200, Error: true})
	rb := NewRegistry()
	rb.Begin(Call{SessionID: "shared", Started: now})
	pb := BuildPart("b", now, rb, wb, 50)
	raw, err := json.Marshal(pb)
	if err != nil {
		t.Fatal(err)
	}
	var back Part
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	v := Merge([]Part{BuildPart("a", now, NewRegistry(), wa, 50), back}, 50)
	if v.Instances != 2 || v.Stats.Requests != 3 || v.Stats.Errors != 1 || v.Stats.CostUSD != 3 || v.Stats.RunningNow != 1 {
		t.Fatalf("stats = %+v", v.Stats)
	}
	if p50 := *v.Stats.P50MS; math.Abs(p50-200)/200 > 0.02 {
		t.Fatalf("p50 = %v, want 200 within 2%%", p50)
	}
	if v.Working.Total != 2 {
		t.Fatalf("total = %d, want 2", v.Working.Total)
	}
	var shared ViewSession
	for _, s := range v.Working.Items {
		if s.SessionID == "shared" {
			shared = s
		}
	}
	if shared.Calls != 2 || shared.Tokens != 15 || shared.CostUSD != 3 || shared.Running != 1 {
		t.Fatalf("shared = %+v", shared)
	}
}

type fakeShared struct {
	mu      sync.Mutex
	watched int
	others  []Part
}

func (f *fakeShared) Watch(context.Context) error {
	f.mu.Lock()
	f.watched++
	f.mu.Unlock()
	return nil
}
func (f *fakeShared) Watched(context.Context) (bool, error) { return true, nil }
func (f *fakeShared) Publish(context.Context, Part) error   { return nil }
func (f *fakeShared) Others(context.Context, string) ([]Part, error) {
	return f.others, nil
}

func TestHubPushesOneFrameASecondToEveryViewerAndStopsWhenNobodyWatches(t *testing.T) {
	r := NewRegistry()
	w := NewWindow()
	other := BuildPart("other", time.Now(), NewRegistry(), func() *Window { x := NewWindow(); x.Add(Done{SessionID: "far", Tokens: 1}); return x }(), 10)
	sh := &fakeShared{others: []Part{other}}
	h := &Hub{Instance: "me", Registry: r, Window: w, Shared: sh}
	a, stopA := h.Subscribe()
	b, stopB := h.Subscribe()
	r.Begin(Call{SessionID: "here", Started: time.Now()})
	read := func(ch <-chan []byte) View {
		select {
		case raw := <-ch:
			var v View
			if err := json.Unmarshal(raw, &v); err != nil {
				t.Fatal(err)
			}
			return v
		case <-time.After(3 * time.Second):
			t.Fatal("no frame within 3 s")
		}
		return View{}
	}
	read(b)
	va := read(a)
	for deadline := time.Now().Add(3 * time.Second); va.Stats.RunningNow == 0 && time.Now().Before(deadline); {
		va = read(a)
	}
	if va.Instances != 2 || va.Stats.Requests != 1 || va.Stats.RunningNow != 1 {
		t.Fatalf("view = %+v", va)
	}
	stopA()
	stopB()
	time.Sleep(2500 * time.Millisecond)
	h.mu.Lock()
	running := h.running
	h.mu.Unlock()
	if running {
		t.Fatal("the hub still ticks with nobody watching")
	}
	sh.mu.Lock()
	n := sh.watched
	sh.mu.Unlock()
	time.Sleep(1500 * time.Millisecond)
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if sh.watched != n {
		t.Fatal("the view was still marked as watched after the last viewer left")
	}
}

func BenchmarkBeginEnd(b *testing.B) {
	r := NewRegistry()
	c := Call{SessionID: "conversation-123", UserID: "user-456", AppID: "support", AgentID: "main", Model: "claude-sonnet"}
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			r.End(r.Begin(c))
		}
	})
}

func BenchmarkBeginEndWithAViewerReadingEverySecond(b *testing.B) {
	r := NewRegistry()
	for i := 0; i < 100000; i++ {
		r.Begin(Call{SessionID: "busy", Started: time.Now()})
	}
	stop := make(chan struct{})
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				BuildPart("i", time.Now(), r, nil, 50)
			}
		}
	}()
	defer close(stop)
	c := Call{SessionID: "conversation-123", UserID: "user-456", Model: "claude-sonnet"}
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			r.End(r.Begin(c))
		}
	})
}

func BenchmarkWindowAdd(b *testing.B) {
	w := NewWindow()
	d := Done{SessionID: "conversation-123", UserID: "user-456", Model: "m", Tokens: 100, CostUSD: 0.01, LatencyMS: 800, At: time.Now()}
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			w.Add(d)
		}
	})
}
