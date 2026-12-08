//go:build live

package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/config"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/hostwire"
	"github.com/fluxrt/fluxrt/runtime/internal/transport/server"
)

type persistDaemon struct {
	d      *server.Daemon
	cancel context.CancelFunc
	done   chan error
	client *httpClient
	port   int
}

func startPersistDaemon(t *testing.T, port int, jwt, dbPath, sessionsRoot, appsRoot, binDir string, fsConfig []byte) *persistDaemon {
	t.Helper()
	cfg := config.Defaults()
	cfg.Server.Host = "127.0.0.1"
	cfg.Server.Port = port
	cfg.Auth.Enabled = false
	cfg.Auth.DevMode = true
	cfg.Database.DSN = dbPath
	cfg.Sessions.Root = sessionsRoot
	cfg.Apps.Root = appsRoot
	cfg.Logging.Level = "warn"

	cfg.Workers.LLM.Count = 1
	cfg.Workers.LLM.BinaryPath = filepath.Join(binDir, workerBinName("fluxrt-worker-llm"))
	cfg.Workers.LLM.GatewayURL = httpE2EGateway()
	cfg.Workers.LLM.StartTimeout = 20 * time.Second

	cfg.Workers.Pools = []config.WorkerPool{{
		ID:           "fs-pool",
		Modules:      []string{"filesystem"},
		Count:        1,
		BinaryPath:   filepath.Join(binDir, workerBinName("fluxrt-worker")),
		StartTimeout: 15 * time.Second,
		Env: map[string]string{
			"FLUXRT_MODULE_FILESYSTEM_CONFIG": string(fsConfig),
		},
	}}

	d, err := server.Build(&cfg, hostwire.Build)
	if err != nil {
		t.Fatalf("server.Build(port=%d): %v", port, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- d.Start(ctx) }()

	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	probe := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(40 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := probe.Get(base + "/ready")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK && d.LLM() != nil && d.Engine() != nil {
				break
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	if d.LLM() == nil || d.Engine() == nil {
		cancel()
		<-done
		t.Fatalf("daemon(port=%d) never became ready (llm=%v engine=%v)",
			port, d.LLM() != nil, d.Engine() != nil)
	}

	return &persistDaemon{
		d:      d,
		cancel: cancel,
		done:   done,
		port:   port,
		client: &httpClient{
			base: base, jwt: jwt, user: "test-user",
			htc: &http.Client{Timeout: 30 * time.Second},
		},
	}
}

func (p *persistDaemon) stop(t *testing.T) {
	t.Helper()
	p.cancel()
	select {
	case <-p.done:
	case <-time.After(15 * time.Second):
		t.Logf("daemon(port=%d) Start did not return after cancel within 15s", p.port)
	}
}

func TestLive_HTTPe2e_DiskPersistenceColdRehydrate(t *testing.T) {
	if os.Getenv("FLUXRT_LIVE_LLM") != "1" {
		t.Skip("FLUXRT_LIVE_LLM not set — skipping live disk-persistence e2e")
	}
	jwt := httpE2EReadJWT(t)
	binDir := buildHTTPE2EBinaries(t)

	sharedRoot := t.TempDir()
	dbPath := filepath.Join(sharedRoot, "shared.db")
	sessionsRoot := filepath.Join(sharedRoot, "sessions")
	appsRoot := filepath.Join(sharedRoot, "apps")

	ws := filepath.Join(sharedRoot, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	const wantContent = "rendezvous-at-midnight"
	if err := os.WriteFile(filepath.Join(ws, "secret.txt"),
		[]byte(wantContent), 0o644); err != nil {
		t.Fatal(err)
	}
	fsConfig, _ := json.Marshal(map[string]any{
		"workspace":      ws,
		"max_file_bytes": 1048576,
	})

	appSrc := httpE2EWriteApp(t, httpE2EModel())

	basePort := httpE2EPort(t)
	port1, port2 := basePort, basePort+1

	var sid string

	func() {
		p1 := startPersistDaemon(t, port1, jwt, dbPath, sessionsRoot, appsRoot, binDir, fsConfig)
		defer p1.stop(t)

		code, body := p1.client.do(t, "POST", "/api/apps/install",
			map[string]any{"source": appSrc})
		if code != http.StatusOK {
			t.Fatalf("install: %d %s", code, body)
		}

		code, body = p1.client.do(t, "POST",
			"/api/apps/live-e2e-buddy/sessions",
			map[string]any{"title": "persist e2e"})
		if code != http.StatusCreated {
			t.Fatalf("create session: %d %s", code, body)
		}
		var created map[string]any
		if err := json.Unmarshal(body, &created); err != nil {
			t.Fatalf("decode session: %v", err)
		}
		sid, _ = created["session_id"].(string)
		if sid == "" {
			t.Fatalf("no session_id: %s", body)
		}
		t.Logf("session_id = %s", sid)

		msgPath := "/api/apps/live-e2e-buddy/sessions/" + sid + "/messages"
		code, body = p1.client.do(t, "POST", msgPath, map[string]any{
			"content": "Read secret.txt and tell me exactly what's inside.",
		})
		if code != http.StatusCreated {
			t.Fatalf("post message: %d %s", code, body)
		}

		if !waitForAssistant(t, p1.d.SessionStore(), sid, 90*time.Second) {
			dumpSessionEvents(t, p1.d.SessionStore(), sid)
			t.Fatal("daemon#1 : no assistant reply within 90s")
		}

		assertSessionHasTurn(t, p1.d.SessionStore(), sid, wantContent, "daemon#1")
		fctx, fcancel := context.WithTimeout(context.Background(), 5*time.Second)
		p1.d.SessionFlusher().Flush(fctx)
		fcancel()
	}()

	p2 := startPersistDaemon(t, port2, jwt, dbPath, sessionsRoot, appsRoot, binDir, fsConfig)
	defer p2.stop(t)

	code, body := p2.client.do(t, "GET", "/api/apps", nil)
	if code != http.StatusOK {
		t.Fatalf("list apps: %d %s", code, body)
	}
	if !containsAppID(t, body, "live-e2e-buddy") {
		t.Fatalf("app live-e2e-buddy not bootstrapped from DB on cold start : %s", body)
	}
	t.Log("app rehydrated from DB on cold start ✓")

	code, body = p2.client.do(t, "GET",
		"/api/apps/live-e2e-buddy/sessions/"+sid+"/history", nil)
	if code != http.StatusOK {
		t.Fatalf("cold history: %d %s", code, body)
	}
	low := toLower(string(body))
	if !contains(low, toLower(wantContent)) {
		t.Errorf("cold-loaded history missing file content %q : %s", wantContent, body)
	}

	assertSessionHasTurn(t, p2.d.SessionStore(), sid, wantContent, "daemon#2(cold)")

	t.Log("session transcript rehydrated from disk on cold start ✓")
}

func assertSessionHasTurn(t *testing.T, bus *sessionstore.Bus, sid, wantContent, label string) {
	t.Helper()
	state, err := bus.State(sid)
	if err != nil {
		t.Fatalf("%s: State(%s): %v", label, sid, err)
	}
	state.RLock()
	defer state.RUnlock()

	var sawUser, sawAssistantContent, sawToolRead bool
	for _, m := range state.Messages {
		switch m.Role {
		case "user":
			for _, p := range m.Parts {
				if p.Type == sessionstore.PartTypeText &&
					contains(toLower(p.Text), "secret.txt") {
					sawUser = true
				}
			}
		case "assistant":
			for _, p := range m.Parts {
				if p.Type == sessionstore.PartTypeText &&
					contains(toLower(p.Text), toLower(wantContent)) {
					sawAssistantContent = true
				}
				if p.Type == sessionstore.PartTypeToolCall && p.ToolCall != nil {
					if p.ToolCall.Name == "filesystem.read" ||
						p.ToolCall.Name == "filesystem__read" {
						sawToolRead = true
					}
				}
			}
		}
	}
	if !sawUser {
		t.Errorf("%s: user message 'secret.txt' missing from projection", label)
	}
	if !sawToolRead {
		t.Errorf("%s: filesystem.read tool_call missing from projection", label)
	}
	if !sawAssistantContent {
		t.Errorf("%s: assistant reply doesn't echo %q", label, wantContent)
	}
}

func containsAppID(t *testing.T, body []byte, appID string) bool {
	t.Helper()
	return contains(string(body), `"`+appID+`"`)
}

func toLower(s string) string {
	b := []byte(s)
	for i := range b {
		if b[i] >= 'A' && b[i] <= 'Z' {
			b[i] += 'a' - 'A'
		}
	}
	return string(b)
}
