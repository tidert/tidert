package eventstream

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/adapters/transport/realtime/socketio"
	"github.com/fluxrt/fluxrt/runtime/internal/ports"
	"net/http/httptest"
)

// Emit on a not-yet-connected client returns an error instead of panicking on a
// nil conn - the write path is safe to call from any goroutine at any time.
func TestEmit_NotConnected_IsSafe(t *testing.T) {
	c := New(Config{
		BaseURL: "http://127.0.0.1:1", // never dialled in this test
		Token:   func(context.Context) (string, error) { return "t", nil },
		Logger:  discardLogger(),
	})
	if err := c.Emit("join_session", map[string]any{"session_id": "s"}); err == nil {
		t.Fatal("Emit on a disconnected client must return an error, not succeed")
	}
}

// The client reconnects and RE-runs OnConnect after the server drops the socket,
// so a daemon restart mid-life is recovered automatically (the basis for the
// watermark replay in Phase B). Also exercises the write path under the new
// deadlines across two connection lifecycles.
func TestReconnect_ReRunsOnConnect(t *testing.T) {
	opts := socketio.DefaultOptions()
	opts.Namespace = "/events"
	opts.PingInterval = 100 * time.Millisecond
	opts.PingTimeout = 200 * time.Millisecond
	srv := socketio.New(opts, discardLogger())
	srv.SetAuthHandler(func(_ context.Context, _ string, md map[string]any) error {
		if md != nil {
			md["__user_id"] = "u1"
		}
		return nil
	})

	var sockets atomic.Int32
	srv.OnConnection(func(_ context.Context, cl ports.RealtimeClient) error {
		sockets.Add(1)
		// Drop the very first connection right after it lands to force a reconnect.
		if sockets.Load() == 1 {
			go func() {
				time.Sleep(50 * time.Millisecond)
				cl.Disconnect()
			}()
		}
		return cl.Emit("event", map[string]any{"type": "connected"})
	})

	hs := httptest.NewServer(srv.Handler())
	defer hs.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()

	var onConnectCalls atomic.Int32
	connected := make(chan struct{}, 4)
	c := New(Config{
		BaseURL:   hs.URL,
		Token:     func(context.Context) (string, error) { return "t", nil },
		OnConnect: func(EmitFunc) { onConnectCalls.Add(1) },
		OnEvent: func(_ string, data json.RawMessage) {
			var env struct {
				Type string `json:"type"`
			}
			_ = json.Unmarshal(data, &env)
			if env.Type == "connected" {
				select {
				case connected <- struct{}{}:
				default:
				}
			}
		},
		Logger: discardLogger(),
	})
	go c.Run(ctx)

	// Expect two distinct connects: the first (dropped) and the reconnect.
	for i := 0; i < 2; i++ {
		select {
		case <-connected:
		case <-ctx.Done():
			t.Fatalf("only saw %d connect(s); reconnect after a server-side drop did not happen", i)
		}
	}
	if got := onConnectCalls.Load(); got < 2 {
		t.Fatalf("OnConnect must run on every (re)connect; got %d", got)
	}
}
