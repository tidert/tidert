package bash

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/domain/tool"
)

func TestModule_ParallelForegroundCallsRunConcurrentlyAndPreservePrimaryState(t *testing.T) {
	m := testModule(t)
	ctx := tool.WithIdentity(context.Background(), tool.Identity{AppID: "app", SessionID: "par_sess"})

	// Prime primary shell with directory and exported variable.
	setupRaw, _ := json.Marshal(runParams{Command: `mkdir -p work && cd work && export PRIMARY_SECRET=keep_123`})
	if res, err := m.run(ctx, setupRaw); err != nil || !res.Success {
		t.Fatalf("setup failed: err=%v res=%+v", err, res)
	}

	// Fire 4 concurrent commands sleeping 300ms each; serial execution would take >=1.2s.
	const workers = 4
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	start := time.Now()
	for i := 0; i < workers; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			raw, _ := json.Marshal(runParams{
				Command: fmt.Sprintf(`sleep 0.3 && printf 'W%d:%%s\n' "$(basename "$PWD")"`, i),
			})
			res, err := m.run(ctx, raw)
			if err != nil || !res.Success {
				errs <- fmt.Errorf("worker %d failed: err=%v res=%+v", i, err, res)
				return
			}
			rr := res.Data.(runResult)
			want := fmt.Sprintf("W%d:work", i)
			if !strings.Contains(rr.Stdout, want) {
				errs <- fmt.Errorf("worker %d expected %q in stdout, got %q", i, want, rr.Stdout)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > 950*time.Millisecond {
		t.Fatalf("parallel bash.run calls serialized instead of running concurrently: took %s", elapsed)
	}

	// Primary shell must still retain PRIMARY_SECRET and cwd=work afterwards.
	checkRaw, _ := json.Marshal(runParams{Command: `printf '%s:%s\n' "$(basename "$PWD")" "$PRIMARY_SECRET"`})
	res, err := m.run(ctx, checkRaw)
	if err != nil || !res.Success {
		t.Fatalf("post-parallel check failed: err=%v res=%+v", err, res)
	}
	if rr := res.Data.(runResult); strings.TrimSpace(rr.Stdout) != "work:keep_123" {
		t.Fatalf("primary shell state lost after parallel burst: got %q", rr.Stdout)
	}
}
