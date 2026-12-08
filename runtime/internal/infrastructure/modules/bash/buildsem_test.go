package bash

import (
	"context"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
)

func TestIsHeavyBuild(t *testing.T) {
	heavy := []string{
		"npm install", "npm ci", "npm i", "npm run build", "npm run build:builder",
		"pnpm install", "yarn add react", "bun install", "vite build", "next build",
		"cd app && npm ci && npm run build",
	}
	light := []string{
		"ls -la", "git status", "npm run dev", "npm run lint", "cat package.json",
		"npm info react", "echo build", "node server.js",
	}
	for _, c := range heavy {
		if !isHeavyBuild(c) {
			t.Errorf("expected heavy: %q", c)
		}
	}
	for _, c := range light {
		if isHeavyBuild(c) {
			t.Errorf("expected light (not gated): %q", c)
		}
	}
}

func TestAcquireBuildSlot_CapsConcurrency(t *testing.T) {
	m := &Module{buildSem: make(chan struct{}, 1)}
	ctx := context.Background()

	// First heavy build takes the only slot.
	rel1 := m.acquireBuildSlot(ctx, "npm run build")
	if rel1 == nil {
		t.Fatal("first build should acquire a slot")
	}

	// Second heavy build must wait while the slot is held.
	got := make(chan struct{})
	go func() {
		rel2 := m.acquireBuildSlot(ctx, "npm ci")
		close(got)
		if rel2 != nil {
			rel2()
		}
	}()
	select {
	case <-got:
		t.Fatal("second build should have blocked while the slot was held")
	case <-time.After(100 * time.Millisecond):
		// expected: still waiting
	}

	rel1() // free the slot
	select {
	case <-got: // now it proceeds
	case <-time.After(time.Second):
		t.Fatal("second build should proceed once the slot is freed")
	}
}

func TestAcquireBuildSlot_PerUserCap(t *testing.T) {
	// Global generous (2), per-user tight (1): a single user can hold only 1.
	m := &Module{buildSem: make(chan struct{}, 2), maxBuildsPerUser: 1}
	ctxA := tool.WithIdentity(context.Background(), tool.Identity{UserID: "alice"})
	ctxB := tool.WithIdentity(context.Background(), tool.Identity{UserID: "bob"})

	relA1 := m.acquireBuildSlot(ctxA, "npm run build")
	if relA1 == nil {
		t.Fatal("alice's first build should acquire")
	}
	// Alice's second heavy build must wait (per-user cap = 1).
	got := make(chan struct{})
	go func() {
		r := m.acquireBuildSlot(ctxA, "npm ci")
		close(got)
		if r != nil {
			r()
		}
	}()
	select {
	case <-got:
		t.Fatal("alice's 2nd concurrent build should block on the per-user cap")
	case <-time.After(100 * time.Millisecond):
	}
	// Bob is unaffected — different account, global slot still free.
	relB := m.acquireBuildSlot(ctxB, "npm run build")
	if relB == nil {
		t.Fatal("bob should acquire his own per-user slot")
	}
	relB()
	relA1() // free alice's slot → her queued build proceeds
	select {
	case <-got:
	case <-time.After(time.Second):
		t.Fatal("alice's queued build should proceed after she frees a slot")
	}
}

func TestAcquireBuildSlot_NoGating(t *testing.T) {
	// Uncapped daemon (nil sem, e.g. desktop): never gates.
	m := &Module{buildSem: nil}
	if m.acquireBuildSlot(context.Background(), "npm run build") != nil {
		t.Error("uncapped daemon must not gate builds")
	}

	// Light command is never gated even when capped.
	m = &Module{buildSem: make(chan struct{}, 1)}
	if m.acquireBuildSlot(context.Background(), "git status") != nil {
		t.Error("light command must not be gated")
	}

	// Background dev server is never gated.
	bg := tool.WithBackground(context.Background())
	if m.acquireBuildSlot(bg, "npm run dev") != nil {
		t.Error("background command must not be gated")
	}
}
