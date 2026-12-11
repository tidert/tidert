package subagent_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
	"github.com/tidert/tidert/runtime/internal/application/subagent"
	"github.com/tidert/tidert/runtime/pkg/harness"
)

type nopSink struct{}

func (nopSink) AppendDurable(context.Context, sessionstore.Event) (uint64, error) { return 1, nil }

type instantRunner struct{}

func (instantRunner) RunSubAgent(_ context.Context, spec harness.SubAgentSpec) (harness.AgentResult, error) {
	return harness.AgentResult{RunID: spec.RunID, Status: "completed", Content: "done"}, nil
}

func BenchmarkSpawnAndWaitAll(b *testing.B) {
	for _, n := range []int{100, 1000, 5000} {
		b.Run(fmt.Sprintf("runs=%d", n), func(b *testing.B) {
			m := subagent.New(nil)
			m.AttachRunner(instantRunner{})
			m.AttachSink(nopSink{})
			reqs := make([]subagent.SpawnRequest, n)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				root := fmt.Sprintf("root-%d", i)
				for j := range reqs {
					reqs[j] = subagent.SpawnRequest{AppID: "a", RootSession: root, UserID: "u", AgentID: "writer", Task: "t"}
				}
				ids, err := m.SpawnBatch(context.Background(), reqs)
				if err != nil {
					b.Fatal(err)
				}
				if _, err := m.WaitAll(context.Background(), root, ids, time.Minute); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

type flakyBatchSink struct {
	mu      sync.Mutex
	batches int
	written map[string]int
}

func (s *flakyBatchSink) AppendDurable(_ context.Context, ev sessionstore.Event) (uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ev.Type == sessionstore.EventAgentSpawn {
		s.written[ev.Agent.RunID]++
	}
	return 1, nil
}

func (s *flakyBatchSink) AppendDurableBatch(_ context.Context, evs []sessionstore.Event) ([]uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.batches++
	seqs := make([]uint64, len(evs))
	for i, ev := range evs {
		if i%3 == 1 {
			continue
		}
		seqs[i] = uint64(i + 1)
		s.written[ev.Agent.RunID]++
	}
	return seqs, errors.New("disk full for some entries")
}

func TestSpawnBatchAnnouncesEveryRunExactlyOnce(t *testing.T) {
	sink := &flakyBatchSink{written: map[string]int{}}
	m := subagent.New(nil)
	m.AttachRunner(instantRunner{})
	m.AttachSink(sink)
	reqs := make([]subagent.SpawnRequest, 10)
	for i := range reqs {
		reqs[i] = subagent.SpawnRequest{AppID: "a", RootSession: "root", UserID: "u", AgentID: "writer", Task: "t"}
	}
	ids, err := m.SpawnBatch(context.Background(), reqs)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.WaitAll(context.Background(), "root", ids, time.Minute); err != nil {
		t.Fatal(err)
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if sink.batches != 1 {
		t.Fatalf("%d batch writes, want 1", sink.batches)
	}
	for _, id := range ids {
		if sink.written[id] != 1 {
			t.Fatalf("run %s announced %d times: %v", id, sink.written[id], sink.written)
		}
	}
}
