package integration_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"gorm.io/gorm/logger"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/config"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/hostwire"
	"github.com/fluxrt/fluxrt/runtime/internal/transport/server"
)

const hotPathSettle = 3 * time.Second

func TestHotPath_ATurnSendsNothingToTheDatabase(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and starts a worker")
	}
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"id\":\"x\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"done\"},\"finish_reason\":null}]}\n\n")
		fmt.Fprint(w, "data: {\"id\":\"x\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(llm.Close)

	home := t.TempDir()
	worker := filepath.Join(home, "fluxrt-worker-llm")
	if out, err := exec.Command("go", "build", "-o", worker, "github.com/fluxrt/fluxrt/runtime/cmd/fluxrt-worker-llm").CombinedOutput(); err != nil {
		t.Fatalf("build worker: %v\n%s", err, out)
	}
	t.Setenv("HOME", home)
	t.Setenv("FLUXRT_DATA_DIR", home)
	source := filepath.Join(home, "src", "hot-path")
	if err := os.MkdirAll(source, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "app.yaml"), []byte(fmt.Sprintf(hotPathApp, llm.URL)), 0o644); err != nil {
		t.Fatal(err)
	}
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := probe.Addr().(*net.TCPAddr).Port
	_ = probe.Close()

	cfg := config.Defaults()
	cfg.Server.Host, cfg.Server.Port = "127.0.0.1", port
	cfg.Database.DSN = filepath.Join(home, "d.db")
	if admin := os.Getenv("FLUXRT_HOT_PATH_PG_DSN"); admin != "" {
		cfg.Database.Driver, cfg.Database.DSN = "postgres", hotPathPostgres(t, admin)
	}
	cfg.Sessions.Root = filepath.Join(home, "sessions")
	cfg.Apps.Root = filepath.Join(home, "apps")
	cfg.Background.Manage = false
	cfg.Logging.Level = "error"
	cfg.Workers.Embeddings.Count, cfg.Workers.Tokenizer.Count = 0, 0
	cfg.Workers.LLM.Count = 1
	cfg.Workers.LLM.BinaryPath = worker
	cfg.Workers.LLM.GatewayURL = llm.URL + "/v1"
	cfg.Workers.LLM.StartTimeout = 30 * time.Second
	d, err := server.Build(&cfg, hostwire.Build)
	if err != nil {
		t.Fatal(err)
	}
	recorder := &sqlRecorder{Interface: logger.Discard}
	d.DB().Config.Logger = recorder
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	go func() { stopped <- d.Start(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-stopped:
		case <-time.After(20 * time.Second):
		}
	})
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	user := "anna"
	send := func(method, path string, body any, out any) {
		t.Helper()
		raw, _ := json.Marshal(body)
		req, _ := http.NewRequest(method, base+path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-User-ID", user)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode >= 300 {
			t.Fatalf("%s: %d", path, res.StatusCode)
		}
		if out != nil {
			_ = json.NewDecoder(res.Body).Decode(out)
		}
	}
	post := func(path string, body any, out any) {
		t.Helper()
		send(http.MethodPost, path, body, out)
	}
	ready := time.Now().Add(60 * time.Second)
	for {
		if res, err := http.Get(base + "/ready"); err == nil {
			_ = res.Body.Close()
			if res.StatusCode == http.StatusOK && d.LLM() != nil {
				break
			}
		}
		if time.Now().After(ready) {
			t.Fatal("daemon not ready")
		}
		time.Sleep(50 * time.Millisecond)
	}
	post("/api/apps/install", map[string]any{"source": source}, nil)
	send(http.MethodPut, "/api/apps/hot-path/byok", map[string]any{"enabled": true}, nil)

	turn := func() {
		t.Helper()
		var made struct {
			SessionID string `json:"session_id"`
		}
		post("/api/apps/hot-path/sessions", map[string]any{}, &made)
		ended := make(chan struct{}, 1)
		var seen []string
		var seenMu sync.Mutex
		sub, err := d.SessionStore().Subscribe(made.SessionID, func(ev sessionstore.Event) {
			seenMu.Lock()
			seen = append(seen, string(ev.Type))
			seenMu.Unlock()
			if ev.Type == sessionstore.EventTurnEnded {
				select {
				case ended <- struct{}{}:
				default:
				}
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		defer sub.Cancel()
		post("/api/apps/hot-path/sessions/"+made.SessionID+"/messages", map[string]any{"content": "hi"}, nil)
		select {
		case <-ended:
		case <-time.After(30 * time.Second):
			seenMu.Lock()
			defer seenMu.Unlock()
			t.Fatalf("the turn did not end; events: %v", seen)
		}
	}
	for range 3 {
		turn()
	}
	if err := d.DB().Model(&models.App{}).Where("app_id = ?", "hot-path").Update("legacy_public", true).Error; err != nil {
		t.Fatal(err)
	}
	d.ForgetApp("hot-path")
	for i := range 5 {
		user = fmt.Sprintf("newcomer-%d", i)
		post("/api/apps/hot-path/join", nil, nil)
	}
	time.Sleep(hotPathSettle + 2*time.Second)
	recorder.record(true)
	for i := range 5 {
		user = fmt.Sprintf("newcomer-%d", i)
		turn()
	}
	time.Sleep(hotPathSettle + time.Second)
	if sent := recorder.record(false); len(sent) > 0 {
		t.Fatalf("the first turns of 5 new users sent %d statements to the database:\n%s", len(sent), strings.Join(sent, "\n"))
	}

}

func hotPathPostgres(t *testing.T, admin string) string {
	t.Helper()
	conn, err := sql.Open("pgx", admin)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	name := fmt.Sprintf("hot_path_%d", time.Now().UnixNano())
	if _, err := conn.Exec("CREATE DATABASE " + name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if c, err := sql.Open("pgx", admin); err == nil {
			_, _ = c.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)")
			c.Close()
		}
	})
	u, err := url.Parse(admin)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	return u.String()
}
