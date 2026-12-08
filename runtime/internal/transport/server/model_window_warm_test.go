package server

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/platform/config"
)

func TestATurnOnAModelTheCacheDoesNotKnowFetchesItsWindowInTheBackground(t *testing.T) {
	var asked int
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		if r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer user-token" {
			http.Error(w, "unexpected", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"openai/gpt-6-luna","kind":"chat","max_context_tokens":1050000}]}`))
	}))
	defer gw.Close()
	gwCatalog.mu.Lock()
	gwCatalog.windows, gwCatalog.kinds, gwCatalog.at = nil, nil, time.Time{}
	gwCatalog.mu.Unlock()
	windowWarm.mu.Lock()
	windowWarm.inflight, windowWarm.at = false, time.Time{}
	windowWarm.mu.Unlock()
	t.Cleanup(func() {
		gwCatalog.mu.Lock()
		gwCatalog.windows, gwCatalog.kinds, gwCatalog.at = nil, nil, time.Time{}
		gwCatalog.mu.Unlock()
	})

	d := &Daemon{cfg: &config.Config{}, logger: slog.Default()}
	d.cfg.Workers.LLM.GatewayURL = gw.URL
	if w := d.gatewayModelWindow("openai/gpt-6-luna"); w != 0 {
		t.Fatalf("the cache starts empty, got %d", w)
	}

	start := time.Now()
	d.warmModelWindow("user-token", "openai/gpt-6-luna")
	if time.Since(start) > 50*time.Millisecond {
		t.Fatalf("the turn waited for the gateway: %s", time.Since(start))
	}
	for deadline := time.Now().Add(3 * time.Second); d.gatewayModelWindow("openai/gpt-6-luna") == 0 && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	if w := d.gatewayModelWindow("openai/gpt-6-luna"); w != 1_050_000 {
		t.Fatalf("the window the gateway gives is known after the warm: got %d", w)
	}

	d.warmModelWindow("user-token", "openai/gpt-6-luna")
	d.warmModelWindow("user-token", "unknown/model")
	time.Sleep(50 * time.Millisecond)
	if asked != 1 {
		t.Fatalf("a known window asks nothing, an unknown one at most once a minute: the gateway was asked %d times", asked)
	}
}
