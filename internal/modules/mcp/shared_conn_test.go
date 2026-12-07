package mcp

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func inner(c mcpConn) mcpConn {
	if s, ok := c.(*sharedConn); ok {
		return s.mcpConn
	}
	return c
}

type slowConn struct {
	fakeConn
	release chan struct{}
	mu      sync.Mutex
	shut    bool
}

func (s *slowConn) callTool(ctx context.Context, name string, _ any) (*mcpsdk.CallToolResult, error) {
	select {
	case <-s.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.shut {
		return nil, errors.New("connection closed: calling \"tools/call\": client is closing")
	}
	return &mcpsdk.CallToolResult{Content: []mcpsdk.Content{&mcpsdk.TextContent{Text: "ok:" + name}}}, nil
}

func (s *slowConn) close() error {
	s.mu.Lock()
	s.shut = true
	s.mu.Unlock()
	return nil
}

func (s *slowConn) isShut() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.shut
}

func TestPool_AReplacedConnectionFinishesTheCallsItCarries(t *testing.T) {
	first := &slowConn{release: make(chan struct{})}
	second := &slowConn{release: make(chan struct{})}
	close(second.release)
	var dials atomic.Int32
	p := fastPool(func(context.Context, connectSpec) (mcpConn, error) {
		if dials.Add(1) == 1 {
			return first, nil
		}
		return second, nil
	})
	ctx := context.Background()
	if _, err := p.connect(ctx, "srv", connectSpec{}); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := p.callTool(ctx, "srv", "slow", nil)
		done <- err
	}()
	time.Sleep(20 * time.Millisecond)
	if _, err := p.reconnect(ctx, "srv"); err != nil {
		t.Fatal(err)
	}
	if first.isShut() {
		t.Fatal("the old connection was closed while a call was still on it")
	}
	close(first.release)
	if err := <-done; err != nil {
		t.Fatalf("the call in flight failed: %v", err)
	}
	deadline := time.Now().Add(time.Second)
	for !first.isShut() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !first.isShut() {
		t.Fatal("the old connection was never closed once its call ended")
	}
	if _, err := p.callTool(ctx, "srv", "next", nil); err != nil {
		t.Fatalf("a call after the swap: %v", err)
	}
}

func TestPool_ACallThatFailsDoesNotReplaceAConnectionAnotherCallAlreadyReplaced(t *testing.T) {
	var dials atomic.Int32
	p := fastPool(func(context.Context, connectSpec) (mcpConn, error) {
		dials.Add(1)
		return &fakeConn{}, nil
	})
	ctx := context.Background()
	if _, err := p.connect(ctx, "srv", connectSpec{}); err != nil {
		t.Fatal(err)
	}
	used, _ := p.connOf("srv")
	if _, err := p.reconnectFrom(ctx, "srv", used); err != nil {
		t.Fatal(err)
	}
	if _, err := p.reconnectFrom(ctx, "srv", used); err != nil {
		t.Fatal(err)
	}
	if got := dials.Load(); got != 2 {
		t.Fatalf("dialled %d times, want 2: the second failure on the old connection must reuse the new one", got)
	}
}

// A new token or config connects the server again. The old connection stays usable until the new one is in place:
// a call made while the new one dials must not land on a closed connection ("client is closing", a host app's staging,
// 30 Nov and 1 Dec, the first calls after a runtime start).
func TestPool_ACallMadeWhileTheServerConnectsAgainUsesAnOpenConnection(t *testing.T) {
	first := &slowConn{release: make(chan struct{})}
	close(first.release)
	second := &slowConn{release: make(chan struct{})}
	close(second.release)
	dialing := make(chan struct{})
	proceed := make(chan struct{})
	var dials atomic.Int32
	p := fastPool(func(context.Context, connectSpec) (mcpConn, error) {
		if dials.Add(1) == 1 {
			return first, nil
		}
		close(dialing)
		<-proceed
		return second, nil
	})
	ctx := context.Background()
	if _, err := p.connect(ctx, "srv", connectSpec{}); err != nil {
		t.Fatal(err)
	}
	connected := make(chan error, 1)
	go func() {
		_, err := p.connect(ctx, "srv", connectSpec{})
		connected <- err
	}()
	<-dialing
	if _, err := p.callTool(ctx, "srv", "during", nil); err != nil {
		t.Fatalf("a call while the server connects again: %v", err)
	}
	close(proceed)
	if err := <-connected; err != nil {
		t.Fatal(err)
	}
	if !first.isShut() {
		t.Fatal("the replaced connection must be closed once it is idle")
	}
	if _, err := p.callTool(ctx, "srv", "after", nil); err != nil || second.isShut() {
		t.Fatalf("a call on the new connection: %v", err)
	}
}
