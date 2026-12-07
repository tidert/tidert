package openairealtime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/fluxrt/fluxrt/gateway/internal/modal"
)

func TestRealtimeWSURL(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		// Dashboard rows are entered as HTTP bases, same value chat uses.
		{"http://127.0.0.1:8000", "ws://127.0.0.1:8000/v1/realtime"},
		{"http://127.0.0.1:8000/", "ws://127.0.0.1:8000/v1/realtime"},
		{"http://127.0.0.1:8000/v1", "ws://127.0.0.1:8000/v1/realtime"},
		{"https://speaches.internal/v1", "wss://speaches.internal/v1/realtime"},
		// Already-WS values pass through with only path completion.
		{"ws://127.0.0.1:8004/v1/realtime", "ws://127.0.0.1:8004/v1/realtime"},
		{"wss://api.openai.com/v1/realtime", "wss://api.openai.com/v1/realtime"},
		{"ws://host:9000", "ws://host:9000/v1/realtime"},
		// Azure-style custom path: completed, not rewritten.
		{"https://myrg.openai.azure.com/openai/realtime", "wss://myrg.openai.azure.com/openai/realtime"},
		// Garbage is passed through untouched — Dial surfaces the error.
		{"not a url", "not a url"},
	}
	for _, tc := range cases {
		if got := realtimeWSURL(tc.in); got != tc.want {
			t.Errorf("realtimeWSURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// The precedence contract: credential base_url (DB) > provider-level
// override (env) > OpenAI default. Verified end-to-end against a real
// WS server so the scheme conversion + query-param append are covered
// too.
func TestOpen_BaseURLPrecedence(t *testing.T) {
	gotPath := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		gotPath <- r.URL.Path + "?" + r.URL.RawQuery
		c.Close(websocket.StatusNormalClosure, "done")
	}))
	defer srv.Close()

	// opts.BaseURL (as an operator would type it: http, no path) must
	// beat the provider-level override.
	p := New("ws://127.0.0.1:1/ignored") // unroutable: precedence failure = dial error
	sess, err := p.Open(context.Background(), "whisper-local", "sk-test", modal.RealtimeOpenOptions{
		Model:   "whisper-local",
		BaseURL: srv.URL, // http://127.0.0.1:PORT
	})
	if err != nil {
		t.Fatalf("dial via opts.BaseURL failed: %v", err)
	}
	defer sess.Close("test done")

	select {
	case path := <-gotPath:
		if !strings.HasPrefix(path, "/v1/realtime?") || !strings.Contains(path, "model=whisper-local") {
			t.Fatalf("upstream saw %q, want /v1/realtime?…model=whisper-local", path)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("upstream never accepted the handshake")
	}
}
