package eventstream

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"
)

// TestLive_ConnectsToRealDaemon is the real-server compatibility proof. It is
// SKIPPED unless FLUXRT_ES_URL and FLUXRT_ES_TOKEN are set, so it never runs
// in CI - run it by hand against a real (local or staging) daemon:
//
//	FLUXRT_ES_URL=http://127.0.0.1:8000 FLUXRT_ES_TOKEN='<jwt>' \
//	  FLUXRT_ES_SESSION='<app_id>:<session_id>' \
//	  go test ./internal/background/eventstream/ -run TestLive_ConnectsToRealDaemon -v
//
// It connects, expects the server's `connected` control envelope, optionally
// joins a session, and prints the first events it receives. It changes nothing
// on the daemon - it is just another socket.io client.
func TestLive_ConnectsToRealDaemon(t *testing.T) {
	base := os.Getenv("FLUXRT_ES_URL")
	token := os.Getenv("FLUXRT_ES_TOKEN")
	if base == "" || token == "" {
		t.Skip("set FLUXRT_ES_URL and FLUXRT_ES_TOKEN to run")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	gotConnected := make(chan struct{}, 1)
	gotEvent := make(chan string, 8)

	c := New(Config{
		BaseURL: base,
		Token:   func(context.Context) (string, error) { return token, nil },
		OnConnect: func(emit EmitFunc) {
			// If a session was given, join it so we also receive its events.
			if s := os.Getenv("FLUXRT_ES_SESSION"); s != "" {
				app, sid, ok := splitOnce(s, ":")
				if ok {
					_ = emit("join_session", map[string]any{"app_id": app, "session_id": sid})
				}
			}
		},
		OnEvent: func(name string, data json.RawMessage) {
			var env struct {
				Type string `json:"type"`
			}
			_ = json.Unmarshal(data, &env)
			t.Logf("event %q type=%q payload=%s", name, env.Type, truncate(string(data), 200))
			if env.Type == "connected" {
				select {
				case gotConnected <- struct{}{}:
				default:
				}
			}
			select {
			case gotEvent <- env.Type:
			default:
			}
		},
	})

	go c.Run(ctx)

	select {
	case <-gotConnected:
		t.Log("OK: received the daemon's `connected` envelope - handshake works")
	case <-ctx.Done():
		t.Fatal("never received the connected envelope - handshake failed")
	}

	// Drain a few more events if any arrive within a short window (informational).
	deadline := time.After(3 * time.Second)
	for {
		select {
		case et := <-gotEvent:
			t.Logf("… further event type=%q", et)
		case <-deadline:
			return
		case <-ctx.Done():
			return
		}
	}
}

func splitOnce(s, sep string) (string, string, bool) {
	for i := 0; i+len(sep) <= len(s); i++ {
		if s[i:i+len(sep)] == sep {
			return s[:i], s[i+len(sep):], true
		}
	}
	return s, "", false
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
