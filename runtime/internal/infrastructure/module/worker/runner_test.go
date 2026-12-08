package worker_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"

	domainmodule "github.com/fluxrt/fluxrt/runtime/internal/domain/module"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/module/service"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/worker"
)

var (
	workerBinOnce sync.Once
	workerBinPath string
	workerBinErr  error
)

func buildWorkerBinary(t *testing.T) string {
	t.Helper()
	workerBinOnce.Do(func() {
		dir, err := os.MkdirTemp("", "fluxrt-worker-bin-*")
		if err != nil {
			workerBinErr = err
			return
		}
		exe := filepath.Join(dir, "worker")
		if runtime.GOOS == "windows" {
			exe += ".exe"
		}
		cmd := exec.Command("go", "build", "-o", exe,
			"github.com/fluxrt/fluxrt/runtime/cmd/fluxrt-worker")
		cmd.Stdout = io.Discard
		cmd.Stderr = io.Discard
		if err := cmd.Run(); err != nil {
			workerBinErr = err
			return
		}
		workerBinPath = exe
	})
	if workerBinErr != nil {
		t.Fatalf("build fluxrt-worker: %v", workerBinErr)
	}
	return workerBinPath
}

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func spawnPool(t *testing.T, kind worker.Kind, modules string, count int) (*worker.Manager, func() worker.Conn) {
	t.Helper()
	exe := buildWorkerBinary(t)
	m := worker.NewManager(quietLogger())
	if err := m.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = m.Stop(ctx)
	})

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := m.Spawn(ctx, worker.Spec{
		Kind:         kind,
		Binary:       exe,
		Count:        count,
		StartTimeout: 10 * time.Second,
		Env: map[string]string{
			"FLUXRT_WORKER_MODULES": modules,
		},
	}); err != nil {
		t.Fatalf("spawn: %v", err)
	}

	pick := func() worker.Conn {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		c, err := m.Pick(ctx, kind)
		if err != nil {
			t.Fatalf("pick: %v", err)
		}
		return c
	}
	return m, pick
}

func invoke(t *testing.T, c worker.Conn, req *service.InvokeRequest) *service.InvokeResponse {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out := new(service.InvokeResponse)
	if err := c.GRPC().Invoke(ctx,
		"/"+service.ServiceName+"/"+service.MethodInvoke,
		req, out,
		grpc.CallContentSubtype(service.CodecName),
	); err != nil {
		t.Fatalf("Invoke RPC: %v", err)
	}
	return out
}

func manifests(t *testing.T, c worker.Conn) *service.ManifestsResponse {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out := new(service.ManifestsResponse)
	if err := c.GRPC().Invoke(ctx,
		"/"+service.ServiceName+"/"+service.MethodManifests,
		&service.ManifestsRequest{}, out,
		grpc.CallContentSubtype(service.CodecName),
	); err != nil {
		t.Fatalf("Manifests RPC: %v", err)
	}
	return out
}

func TestWorker_HostsFilesystemAndBash(t *testing.T) {
	_, pick := spawnPool(t, "pool-fs-bash", "filesystem,bash", 1)

	resp := manifests(t, pick())
	if len(resp.Modules) != 2 {
		t.Fatalf("got %d manifests, want 2 ; ids = %v", len(resp.Modules), manifestIDs(resp.Modules))
	}
	ids := manifestIDs(resp.Modules)
	if !contains(ids, "filesystem") || !contains(ids, "bash") {
		t.Errorf("manifests missing expected ids : got %v", ids)
	}
	if resp.WorkerID == "" {
		t.Error("WorkerID empty in Manifests response")
	}
}

func TestWorker_EmptyModulesListMeansNothing(t *testing.T) {
	_, pick := spawnPool(t, "pool-empty", "", 1)

	resp := manifests(t, pick())
	if len(resp.Modules) != 0 {
		t.Errorf("expected 0 modules, got %d", len(resp.Modules))
	}
}

func TestWorker_InvokeFilesystemRead_RoundTrip(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "hello.txt"), []byte("fluxrt-worker-live"), 0o644); err != nil {
		t.Fatal(err)
	}

	exe := buildWorkerBinary(t)
	m := worker.NewManager(quietLogger())
	_ = m.Start()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = m.Stop(ctx)
	})

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cfg := `{"workspace":"` + jsonEscapePath(tmp) + `","max_file_bytes":1048576}`
	if err := m.Spawn(ctx, worker.Spec{
		Kind:   "pool-fs",
		Binary: exe,
		Count:  1,
		Env: map[string]string{
			"FLUXRT_WORKER_MODULES":           "filesystem",
			"FLUXRT_MODULE_FILESYSTEM_CONFIG": cfg,
		},
		StartTimeout: 10 * time.Second,
	}); err != nil {
		t.Fatal(err)
	}

	pickCtx, pickCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer pickCancel()
	c, err := m.Pick(pickCtx, "pool-fs")
	if err != nil {
		t.Fatal(err)
	}

	params, _ := json.Marshal(map[string]any{"path": "hello.txt"})
	resp := invoke(t, c, &service.InvokeRequest{
		ModuleID:  "filesystem",
		ToolName:  "read",
		Params:    params,
		RequestID: "roundtrip-1",
	})

	if !resp.Result.Success {
		t.Fatalf("Invoke unsuccessful : %+v", resp.Result)
	}
	if resp.RequestID != "roundtrip-1" {
		t.Errorf("RequestID lost across worker round-trip : %q", resp.RequestID)
	}
	if resp.DurationMs < 0 {
		t.Errorf("DurationMs negative : %d", resp.DurationMs)
	}
	gotData, _ := json.Marshal(resp.Result.Data)
	if !contains([]string{string(gotData)}, "fluxrt-worker-live") {
		t.Errorf("expected file content in Result.Data ; got %s", gotData)
	}
}

func TestWorker_InvokeUnknownModule_ReturnsErrorResult(t *testing.T) {
	_, pick := spawnPool(t, "pool-bad", "filesystem", 1)
	resp := invoke(t, pick(), &service.InvokeRequest{
		ModuleID: "this-module-is-not-hosted",
		ToolName: "whatever",
	})
	if resp.Result.Success {
		t.Errorf("Result.Success should be false for unknown module")
	}
	if resp.Result.Error == "" {
		t.Error("Result.Error empty — caller has no info")
	}
}

func TestWorker_ConcurrentInvokes(t *testing.T) {
	tmp := t.TempDir()
	_ = os.WriteFile(filepath.Join(tmp, "f.txt"), []byte("ok"), 0o644)

	exe := buildWorkerBinary(t)
	m := worker.NewManager(quietLogger())
	_ = m.Start()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = m.Stop(ctx)
	})

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cfg := `{"workspace":"` + jsonEscapePath(tmp) + `"}`
	if err := m.Spawn(ctx, worker.Spec{
		Kind: "pool-concurrent", Binary: exe, Count: 1,
		Env: map[string]string{
			"FLUXRT_WORKER_MODULES":           "filesystem",
			"FLUXRT_MODULE_FILESYSTEM_CONFIG": cfg,
		},
		StartTimeout: 10 * time.Second,
	}); err != nil {
		t.Fatal(err)
	}

	pickCtx, pickCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer pickCancel()
	c, err := m.Pick(pickCtx, "pool-concurrent")
	if err != nil {
		t.Fatal(err)
	}

	params, _ := json.Marshal(map[string]any{"path": "f.txt"})
	var wg sync.WaitGroup
	errs := make(chan string, 100)
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			out := new(service.InvokeResponse)
			err := c.GRPC().Invoke(ctx,
				"/"+service.ServiceName+"/"+service.MethodInvoke,
				&service.InvokeRequest{ModuleID: "filesystem", ToolName: "read", Params: params},
				out,
				grpc.CallContentSubtype(service.CodecName),
			)
			if err != nil {
				errs <- err.Error()
				return
			}
			if !out.Result.Success {
				errs <- out.Result.Error
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Errorf("concurrent call failed : %s", e)
	}
}

func TestWorker_LoadBalance_RoundRobin(t *testing.T) {
	m, _ := spawnPool(t, "pool-rr", "filesystem", 3)

	seen := map[string]int{}
	for i := 0; i < 30; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		c, err := m.Pick(ctx, "pool-rr")
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		resp := manifests(t, c)
		seen[resp.WorkerID]++
	}
	if len(seen) != 3 {
		t.Fatalf("expected to see all 3 workers, got %d : %v", len(seen), seen)
	}
}

func manifestIDs(in []domainmodule.Manifest) []string {
	out := make([]string, len(in))
	for i, m := range in {
		out[i] = m.ID
	}
	return out
}

func contains(haystack []string, needle string) bool {
	for _, s := range haystack {
		if len(needle) <= len(s) {
			for i := 0; i+len(needle) <= len(s); i++ {
				if s[i:i+len(needle)] == needle {
					return true
				}
			}
		}
	}
	return false
}

func jsonEscapePath(p string) string {
	b, _ := json.Marshal(p)
	return string(b[1 : len(b)-1])
}
