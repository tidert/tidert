package bash

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/workdir"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
)

type capturingNotifier struct {
	mu sync.Mutex
	n  int
}

func (c *capturingNotifier) FileChanged(string, string, ...string) {
	c.mu.Lock()
	c.n++
	c.mu.Unlock()
}

func (c *capturingNotifier) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n
}

func (c *capturingNotifier) reset() {
	c.mu.Lock()
	c.n = 0
	c.mu.Unlock()
}

func TestRun_ShellAlwaysNotifiesWorkspace(t *testing.T) {
	m := newGoShellModule(t)
	n := &capturingNotifier{}
	pp := workdir.NewPolicy(workdir.Options{Root: m.cfg.Workdir})
	ctx := workdir.WithPathPolicy(context.Background(), pp)
	ctx = tool.WithIdentity(ctx, tool.Identity{SessionID: "s1"})
	ctx = tool.WithFileChangeNotifier(ctx, n)

	run := func(cmd string) {
		raw, _ := json.Marshal(map[string]any{"command": cmd})
		if _, err := m.run(ctx, raw); err != nil {
			t.Fatalf("%q: %v", cmd, err)
		}
	}

	run(`echo hi > made.txt`)
	if n.count() < 1 {
		t.Fatal("a file-creating shell command must notify the workspace")
	}
	before := n.count()
	run(`echo just-reading`)
	if n.count() <= before {
		t.Fatalf("every command must notify (robust to mv/rename), count %d -> %d", before, n.count())
	}
}

func TestRun_NoNotifierOnContextIsSafe(t *testing.T) {
	m := newGoShellModule(t)
	raw, _ := json.Marshal(map[string]any{"command": `echo hi > made.txt`})
	if _, err := m.run(context.Background(), raw); err != nil {
		t.Fatalf("run without notifier: %v", err)
	}
}
