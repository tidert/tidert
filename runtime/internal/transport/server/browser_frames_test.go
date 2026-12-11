package server

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/core/eventbus"
	"github.com/tidert/tidert/runtime/internal/domain/ports"
)

func TestBrowserFrames_FromEitherBrowserModuleReachTheSessionUnderOneName(t *testing.T) {
	bus := eventbus.New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	rt := newFakeRealtime()
	d := &Daemon{eventBus: bus, rt: rt}
	d.subscribeBrowserFrames()

	publish := func(topic string, data map[string]any) {
		if err := bus.Publish(context.Background(), ports.Event{Topic: topic, Type: topic, Data: data, Metadata: map[string]any{"session_id": "s1"}}); err != nil {
			t.Fatal(err)
		}
	}
	publish("browser.browser.live", map[string]any{"active": true, "url": "https://example.com"})
	publish("browser.browser.frame", map[string]any{"frame": "abc"})
	publish("web.browser.frame", map[string]any{"frame": "def"})

	deadline := time.Now().Add(3 * time.Second)
	for {
		rt.mu.Lock()
		got := map[string]int{}
		for _, e := range rt.emits {
			if e.Room == "session:s1" {
				got[e.Event]++
			}
		}
		rt.mu.Unlock()
		if got["web.browser.live"] == 1 && got["web.browser.frame"] == 2 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the agent's browser frames from the browser module reach the session as web.browser.*, got %v", got)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
