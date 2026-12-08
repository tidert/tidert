package integration_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/harness/hostwire"
	"github.com/fluxrt/fluxrt/runtime/pkg/harness/harnesstest/config"
	"github.com/fluxrt/fluxrt/runtime/pkg/harness/harnesstest/server"
)

var (
	d5BinOnce sync.Once
	d5BinDir  string
	d5BinErr  error
)

func buildWorkerBinaryForD5(t *testing.T) string {
	t.Helper()
	d5BinOnce.Do(func() {
		dir, err := os.MkdirTemp("", "d5-bins-*")
		if err != nil {
			d5BinErr = err
			return
		}
		exe := filepath.Join(dir, "fluxrt-worker")
		if runtime.GOOS == "windows" {
			exe += ".exe"
		}
		cmd := exec.Command("go", "build", "-o", exe,
			"github.com/fluxrt/fluxrt/runtime/cmd/fluxrt-worker")
		cmd.Stdout = io.Discard
		cmd.Stderr = io.Discard
		if err := cmd.Run(); err != nil {
			d5BinErr = err
			return
		}
		d5BinDir = dir
	})
	if d5BinErr != nil {
		t.Fatalf("build fluxrt-worker: %v", d5BinErr)
	}
	return d5BinDir
}

func TestLive_WorkerPool_DispatchesViaProxy(t *testing.T) {
	binDir := buildWorkerBinaryForD5(t)
	t.Logf("worker binary in : %s", binDir)

	ws := filepath.Join(t.TempDir(), "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	want := "served-by-worker-subprocess"
	if err := os.WriteFile(filepath.Join(ws, "hello.txt"), []byte(want), 0o644); err != nil {
		t.Fatal(err)
	}

	fsConfig, _ := json.Marshal(map[string]any{
		"workspace":      ws,
		"max_file_bytes": 1048576,
	})

	cfg := config.Defaults()
	cfg.Server.Port = pickEphemeralPort(t)
	cfg.Server.Host = "127.0.0.1"
	cfg.Auth.Enabled = false
	cfg.Auth.DevMode = true
	cfg.Database.DSN = filepath.Join(t.TempDir(), "d5.db")
	cfg.Sessions.Root = filepath.Join(t.TempDir(), "sessions")
	cfg.Apps.Root = filepath.Join(t.TempDir(), "apps")
	cfg.Workers.LLM.Count = 0
	cfg.Workers.Pools = []config.WorkerPool{
		{
			ID:           "fs-pool",
			Modules:      []string{"filesystem"},
			Count:        1,
			BinaryPath:   filepath.Join(binDir, workerExeName()),
			StartTimeout: 15 * time.Second,
			Env: map[string]string{
				"FLUXRT_MODULE_FILESYSTEM_CONFIG": string(fsConfig),
			},
		},
	}
	cfg.Logging.Level = "warn"

	d, err := server.Build(&cfg, hostwire.Build)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	startDone := make(chan error, 1)
	go func() { startDone <- d.Start(ctx) }()

	deadline := time.Now().Add(15 * time.Second)
	var dispatched bool
	for time.Now().Before(deadline) {
		bus := d.ServiceBus()
		if bus != nil {
			params, _ := json.Marshal(map[string]any{"path": "hello.txt"})
			res, callErr := bus.Call(context.Background(), "filesystem", "read", params)
			if callErr == nil && res.Success {
				data, _ := json.Marshal(res.Data)
				if contains(string(data), want) {
					dispatched = true
					t.Logf("worker-served content received via proxy : %s", data)
					break
				}
			}
		}
		time.Sleep(200 * time.Millisecond)
	}

	cancel()
	select {
	case err := <-startDone:
		_ = err
	case <-time.After(10 * time.Second):
		t.Log("daemon Start did not return after cancel within 10s (will be killed)")
	}

	if !dispatched {
		t.Fatal("filesystem.read via worker pool never returned the worker-served content")
	}
}

func TestLive_WorkerPool_FallsBackToInProc_IfPoolSpawnFails(t *testing.T) {
	cfg := config.Defaults()
	cfg.Server.Port = pickEphemeralPort(t)
	cfg.Auth.Enabled = false
	cfg.Auth.DevMode = true
	cfg.Database.DSN = filepath.Join(t.TempDir(), "d5b.db")
	cfg.Sessions.Root = filepath.Join(t.TempDir(), "sessions")
	cfg.Apps.Root = filepath.Join(t.TempDir(), "apps")
	cfg.Workers.LLM.Count = 0
	cfg.Workers.Pools = []config.WorkerPool{
		{
			ID:           "ghost-pool",
			Modules:      []string{"filesystem"},
			Count:        1,
			BinaryPath:   "/this/binary/does/not/exist",
			StartTimeout: 2 * time.Second,
			BackoffMin:   50 * time.Millisecond,
			BackoffMax:   100 * time.Millisecond,
			MaxFailures:  1,
		},
	}
	cfg.Logging.Level = "error"

	d, err := server.Build(&cfg, hostwire.Build)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	startDone := make(chan error, 1)
	go func() { startDone <- d.Start(ctx) }()

	deadline := time.Now().Add(10 * time.Second)
	healthy := false
	for time.Now().Before(deadline) {
		if d.ServiceBus() != nil {
			healthy = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}

	cancel()
	select {
	case <-startDone:
	case <-time.After(10 * time.Second):
	}

	if !healthy {
		t.Fatal("daemon did not become healthy despite pool spawn failure (should fall back)")
	}
}

func workerExeName() string {
	if runtime.GOOS == "windows" {
		return "fluxrt-worker.exe"
	}
	return "fluxrt-worker"
}

func pickEphemeralPort(t *testing.T) int {
	t.Helper()
	return 19000 + (os.Getpid() % 1000) + intHashTime()
}

func intHashTime() int {
	s := strconv.FormatInt(time.Now().UnixNano(), 10)
	h := 0
	for i := len(s) - 4; i < len(s); i++ {
		h = h*10 + int(s[i]-'0')
	}
	return h % 100
}

func contains(s, sub string) bool {
	if len(sub) > len(s) {
		return false
	}
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

var _ = slog.LevelDebug
