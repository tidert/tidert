package eventstream

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/adapters/transport/realtime/socketio"
	"github.com/fluxrt/fluxrt/runtime/internal/ports"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// TestCompat_AgainstRealServerLibrary proves our hand-rolled client is wire-
// compatible with the ACTUAL socket.io server library the daemon uses
// (zishang520 v3). It stands up that library in the test - a throwaway server,
// on a random port - and exercises the full path: EIO4 direct-websocket
// handshake, auth carried in the Socket.IO CONNECT packet, receiving server
// events, and a join_session round-trip. Nothing here touches the daemon; it is
// the same dependency the daemon already builds against.
func TestCompat_AgainstRealServerLibrary(t *testing.T) {
	opts := socketio.DefaultOptions()
	opts.Namespace = "/events"
	opts.PingInterval = 150 * time.Millisecond
	opts.PingTimeout = 300 * time.Millisecond
	srv := socketio.New(opts, discardLogger())

	// Accept any non-empty token, mirroring the daemon's auth-then-user-id shape.
	srv.SetAuthHandler(func(_ context.Context, token string, md map[string]any) error {
		if token == "" {
			return fmt.Errorf("missing token")
		}
		if md != nil {
			md["__user_id"] = "u1"
		}
		return nil
	})
	// On connect, mirror the daemon: push a `connected` control envelope.
	srv.OnConnection(func(_ context.Context, c ports.RealtimeClient) error {
		return c.Emit("event", map[string]any{"type": "connected", "kind": "system"})
	})
	// On join_session, push a session event back (like a real turn would).
	srv.OnEvent("join_session", func(_ context.Context, c ports.RealtimeClient, _ any) error {
		return c.Emit("event", map[string]any{"type": "turn_ended", "seq": 42})
	})

	hs := httptest.NewServer(srv.Handler())
	defer hs.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	events := make(chan string, 16)
	c := New(Config{
		BaseURL: hs.URL,
		Token:   func(context.Context) (string, error) { return "test-token", nil },
		OnConnect: func(emit EmitFunc) {
			_ = emit("join_session", map[string]any{"app_id": "a1", "session_id": "s1"})
		},
		OnEvent: func(_ string, data json.RawMessage) {
			var env struct {
				Type string `json:"type"`
			}
			_ = json.Unmarshal(data, &env)
			select {
			case events <- env.Type:
			default:
			}
		},
		Logger: discardLogger(),
	})
	go c.Run(ctx)

	var sawConnected, sawTurnEnded bool
	for !(sawConnected && sawTurnEnded) {
		select {
		case et := <-events:
			switch et {
			case "connected":
				sawConnected = true
			case "turn_ended":
				sawTurnEnded = true
			}
		case <-ctx.Done():
			t.Fatalf("timed out waiting for events (connected=%v turn_ended=%v) - client is NOT compatible with the real server", sawConnected, sawTurnEnded)
		}
	}
	t.Log("OK: handshake + auth + event receive + join_session round-trip all work against the real server library")
}
