package subagent_test

import (
	"context"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
	"github.com/tidert/tidert/runtime/internal/application/subagent"
	"github.com/tidert/tidert/runtime/pkg/harness"
)

type recordingSink struct {
	mu      sync.Mutex
	events  []sessionstore.Event
	batches int
}

func (s *recordingSink) AppendDurable(_ context.Context, ev sessionstore.Event) (uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, ev)
	return uint64(len(s.events)), nil
}

func (s *recordingSink) AppendDurableBatch(_ context.Context, evs []sessionstore.Event) ([]uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.batches++
	seqs := make([]uint64, len(evs))
	for i, ev := range evs {
		s.events = append(s.events, ev)
		seqs[i] = uint64(len(s.events))
	}
	return seqs, nil
}

func (s *recordingSink) progress(runID string) []sessionstore.AgentPayload {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []sessionstore.AgentPayload
	for _, ev := range s.events {
		if ev.Type == sessionstore.EventAgentProgress && ev.Agent.RunID == runID {
			out = append(out, *ev.Agent)
		}
	}
	return out
}

func TestProgress_IsPublishedAsSoonAsTheRunChanges(t *testing.T) {
	sink := &recordingSink{}
	release := make(chan struct{})
	m := subagent.New(nil)
	m.AttachSink(sink)
	m.AttachRunner(scriptedRunner{do: func(ctx context.Context, spec harness.SubAgentSpec) error {
		harness.RecorderFromContext(ctx).AddToolCall("mail.read")
		<-release
		return nil
	}})
	id, err := m.Spawn(context.Background(), subagent.SpawnRequest{AppID: "a", RootSession: "root", AgentID: "w"})
	if err != nil {
		t.Fatal(err)
	}
	defer close(release)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if p := sink.progress(id); len(p) > 0 {
			if p[len(p)-1].ToolCalls != 1 || p[len(p)-1].CurrentTool != "mail.read" {
				t.Fatalf("progress does not carry the tool call: %+v", p[len(p)-1])
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("a tool call was not published within a second")
}

func TestProgress_ABurstOfChangesIsCoalescedAndEndsExact(t *testing.T) {
	sink := &recordingSink{}
	release := make(chan struct{})
	m := subagent.New(nil)
	m.AttachSink(sink)
	m.AttachRunner(scriptedRunner{do: func(ctx context.Context, spec harness.SubAgentSpec) error {
		rec := harness.RecorderFromContext(ctx)
		for i := 0; i < 5000; i++ {
			rec.AddToolCall("search")
		}
		<-release
		return nil
	}})
	id, err := m.Spawn(context.Background(), subagent.SpawnRequest{AppID: "a", RootSession: "root", AgentID: "w"})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		p := sink.progress(id)
		if len(p) > 0 && p[len(p)-1].ToolCalls == 5000 {
			if len(p) > 2500 {
				t.Fatalf("5000 changes wrote %d progress events: changes are not coalesced", len(p))
			}
			for i := 1; i < len(p); i++ {
				if p[i].ToolCalls < p[i-1].ToolCalls {
					t.Fatalf("progress went backwards: %d after %d", p[i].ToolCalls, p[i-1].ToolCalls)
				}
			}
			close(release)
			return
		}
		time.Sleep(time.Millisecond)
	}
	close(release)
	t.Fatalf("the last change never reached the journal: %d events", len(sink.progress(id)))
}

func TestProgress_ARunHoldsOneGoroutineAndAnIdleRunWritesNothing(t *testing.T) {
	sink := &recordingSink{}
	release := make(chan struct{})
	m := subagent.New(nil)
	m.AttachSink(sink)
	m.AttachRunner(scriptedRunner{do: func(ctx context.Context, spec harness.SubAgentSpec) error {
		<-release
		return nil
	}})
	const n = 500
	before := runtime.NumGoroutine()
	reqs := make([]subagent.SpawnRequest, n)
	for i := range reqs {
		reqs[i] = subagent.SpawnRequest{AppID: "a", RootSession: "root", AgentID: "w"}
	}
	ids, err := m.SpawnBatch(context.Background(), reqs)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if extra := runtime.NumGoroutine() - before; extra > n+5 {
		t.Fatalf("%d runs hold %d goroutines; want one each", n, extra)
	}
	for _, id := range ids {
		if p := sink.progress(id); len(p) != 0 {
			t.Fatalf("an idle run published %d progress events", len(p))
		}
	}
	close(release)
	if _, err := m.WaitAll(context.Background(), "root", ids, 10*time.Second); err != nil {
		t.Fatal(err)
	}
}
