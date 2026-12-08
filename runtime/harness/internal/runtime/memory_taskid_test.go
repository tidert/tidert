package runtime

import (
	"context"
	"sync"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

type taskIDFakeSessions struct{}

func (taskIDFakeSessions) State(string) (*sessionstore.SessionState, error) { return nil, nil }
func (taskIDFakeSessions) AppendDurable(context.Context, sessionstore.Event) (uint64, error) {
	return 0, nil
}
func (taskIDFakeSessions) Append(context.Context, sessionstore.Event) (uint64, error) {
	return 0, nil
}

func TestNextTaskID_UniqueUnderConcurrency(t *testing.T) {
	e := &Engine{Sessions: taskIDFakeSessions{}}
	const n = 200
	ids := make([]string, n)
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func(i int) { defer wg.Done(); ids[i] = e.nextTaskID("sess-1") }(i)
	}
	wg.Wait()

	seen := make(map[string]bool, n)
	for _, id := range ids {
		if seen[id] {
			t.Fatalf("duplicate task id %q under concurrent task_create", id)
		}
		seen[id] = true
	}
	if len(seen) != n {
		t.Fatalf("got %d unique ids, want %d", len(seen), n)
	}

	if got := e.nextTaskID("sess-2"); got != "t1" {
		t.Fatalf("new session first id = %q, want t1", got)
	}
}
