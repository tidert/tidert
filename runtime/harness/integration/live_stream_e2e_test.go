//go:build live

package integration_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	dgruntime "github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/transport/server"
)

func startStreamDaemon(t *testing.T, jwt, binDir string, ws string) *persistDaemon {
	t.Helper()
	fsConfig, _ := json.Marshal(map[string]any{
		"workspace":      ws,
		"max_file_bytes": 1048576,
	})
	root := t.TempDir()
	port := httpE2EPort(t) + 2
	return startPersistDaemon(t, port, jwt,
		filepath.Join(root, "s.db"),
		filepath.Join(root, "sessions"),
		filepath.Join(root, "apps"),
		binDir, fsConfig)
}

func TestLive_HTTPe2e_StreamingDeltas(t *testing.T) {
	if os.Getenv("FLUXRT_LIVE_LLM") != "1" {
		t.Skip("FLUXRT_LIVE_LLM not set — skipping live streaming e2e")
	}
	jwt := httpE2EReadJWT(t)
	binDir := buildHTTPE2EBinaries(t)

	ws := filepath.Join(t.TempDir(), "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	appSrc := httpE2EWriteApp(t, httpE2EModel())

	p := startStreamDaemon(t, jwt, binDir, ws)
	defer p.stop(t)

	if eng := serverEngine(t, p.d); !eng.Streaming {
		t.Fatal("engine.Streaming is false — buildEngine did not wire Runtime.Streaming")
	}

	code, body := p.client.do(t, "POST", "/api/apps/install",
		map[string]any{"source": appSrc})
	if code != http.StatusOK {
		t.Fatalf("install: %d %s", code, body)
	}
	code, body = p.client.do(t, "POST",
		"/api/apps/live-e2e-buddy/sessions", map[string]any{"title": "stream"})
	if code != http.StatusCreated {
		t.Fatalf("create session: %d %s", code, body)
	}
	var created map[string]any
	_ = json.Unmarshal(body, &created)
	sid, _ := created["session_id"].(string)
	if sid == "" {
		t.Fatalf("no session_id: %s", body)
	}

	var (
		deltaCount atomic.Int64
		mu         sync.Mutex
		deltaText  string
	)
	sub, err := p.d.SessionStore().SubscribeAll(func(ev sessionstore.Event) {
		if ev.SessionID != sid {
			return
		}
		if ev.Type == sessionstore.EventAssistantDelta && ev.Message != nil {
			deltaCount.Add(1)
			mu.Lock()
			for _, part := range ev.Message.Parts {
				if part.Type == sessionstore.PartTypeText {
					deltaText += part.Text
				}
			}
			mu.Unlock()
		}
	})
	if err != nil {
		t.Fatalf("SubscribeAll: %v", err)
	}
	defer sub.Cancel()

	msgPath := "/api/apps/live-e2e-buddy/sessions/" + sid + "/messages"
	code, body = p.client.do(t, "POST", msgPath, map[string]any{
		"content": "In one sentence, what is the capital of France?",
	})
	if code != http.StatusCreated {
		t.Fatalf("post message: %d %s", code, body)
	}

	if !waitForAssistant(t, p.d.SessionStore(), sid, 60*time.Second) {
		dumpSessionEvents(t, p.d.SessionStore(), sid)
		t.Fatal("no assistant reply within 60s")
	}
	time.Sleep(500 * time.Millisecond)

	n := deltaCount.Load()
	if n < 2 {
		t.Errorf("expected multiple assistant_delta events (token streaming), got %d", n)
	} else {
		t.Logf("streamed %d assistant_delta events", n)
	}

	mu.Lock()
	streamed := toLower(deltaText)
	mu.Unlock()
	if !contains(streamed, "paris") {
		t.Errorf("streamed deltas don't contain the answer ; got %q", deltaText)
	}
}

func TestLive_HTTPe2e_RunParallelPrimitive(t *testing.T) {
	if os.Getenv("FLUXRT_LIVE_LLM") != "1" {
		t.Skip("FLUXRT_LIVE_LLM not set — skipping live run_parallel e2e")
	}
	jwt := httpE2EReadJWT(t)
	binDir := buildHTTPE2EBinaries(t)

	ws := filepath.Join(t.TempDir(), "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "alpha.txt"), []byte("the-alpha-secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "beta.txt"), []byte("the-beta-secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	appSrc := httpE2EWriteApp(t, httpE2EModel())

	p := startStreamDaemon(t, jwt, binDir, ws)
	defer p.stop(t)

	code, body := p.client.do(t, "POST", "/api/apps/install",
		map[string]any{"source": appSrc})
	if code != http.StatusOK {
		t.Fatalf("install: %d %s", code, body)
	}
	code, body = p.client.do(t, "POST",
		"/api/apps/live-e2e-buddy/sessions", map[string]any{"title": "parallel"})
	if code != http.StatusCreated {
		t.Fatalf("create session: %d %s", code, body)
	}
	var created map[string]any
	_ = json.Unmarshal(body, &created)
	sid, _ := created["session_id"].(string)
	if sid == "" {
		t.Fatalf("no session_id: %s", body)
	}

	var mu sync.Mutex
	toolNames := map[string]int{}
	sub, err := p.d.SessionStore().SubscribeAll(func(ev sessionstore.Event) {
		if ev.SessionID != sid {
			return
		}
		if ev.Type == sessionstore.EventToolCall && ev.Tool != nil {
			mu.Lock()
			toolNames[ev.Tool.Name]++
			mu.Unlock()
		}
	})
	if err != nil {
		t.Fatalf("SubscribeAll: %v", err)
	}
	defer sub.Cancel()

	msgPath := "/api/apps/live-e2e-buddy/sessions/" + sid + "/messages"
	code, body = p.client.do(t, "POST", msgPath, map[string]any{
		"content": "Use the run_parallel tool to read alpha.txt and beta.txt at the same time, then tell me both contents.",
	})
	if code != http.StatusCreated {
		t.Fatalf("post message: %d %s", code, body)
	}

	if !waitForAssistant(t, p.d.SessionStore(), sid, 90*time.Second) {
		dumpSessionEvents(t, p.d.SessionStore(), sid)
		t.Fatal("no assistant reply within 90s")
	}
	time.Sleep(500 * time.Millisecond)

	assertSessionText(t, p.d.SessionStore(), sid, "the-alpha-secret")
	assertSessionText(t, p.d.SessionStore(), sid, "the-beta-secret")

	mu.Lock()
	defer mu.Unlock()
	t.Logf("tool_call events observed : %v", toolNames)
	reads := toolNames["filesystem.read"] + toolNames["filesystem__read"]
	parallel := toolNames["context_builder.run_parallel"] + toolNames["context_builder__run_parallel"]
	if reads == 0 && parallel == 0 {
		t.Errorf("neither filesystem.read nor run_parallel fired : %v", toolNames)
	}
}

func serverEngine(t *testing.T, d *server.Daemon) *dgruntime.Engine {
	t.Helper()
	r := d.Engine()
	if r == nil {
		t.Fatal("daemon engine not wired")
	}
	eng, ok := r.(*dgruntime.Engine)
	if !ok {
		t.Fatalf("daemon engine is not *runtime.Engine: %T", r)
	}
	return eng
}

func assertSessionText(t *testing.T, bus *sessionstore.Bus, sid, want string) {
	t.Helper()
	state, err := bus.State(sid)
	if err != nil {
		t.Fatalf("State: %v", err)
	}
	state.RLock()
	defer state.RUnlock()
	wantLow := toLower(want)
	for _, m := range state.Messages {
		for _, part := range m.Parts {
			if part.Type == sessionstore.PartTypeText && contains(toLower(part.Text), wantLow) {
				return
			}
			if part.Type == sessionstore.PartTypeToolResult && part.ToolResult != nil {
				for _, rp := range part.ToolResult.Parts {
					if rp.Type == sessionstore.PartTypeText && contains(toLower(rp.Text), wantLow) {
						return
					}
				}
			}
		}
	}
	t.Errorf("session %s has no message text containing %q", sid, want)
}
