package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/hooks"
)

func requireGopls(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("gopls"); err != nil {
		t.Skip("gopls not installed; skipping production-path LSP integration test")
	}
}

type liveLSPCaller struct {
	m *Module
}

func (c *liveLSPCaller) Call(ctx context.Context, name string, args map[string]any) (string, error) {
	raw, err := json.Marshal(args)
	if err != nil {
		return "", err
	}
	switch name {
	case "lsp.notify_change":
		res, err := c.m.notifyChange(ctx, raw)
		if err != nil {
			return "", err
		}
		body, _ := json.Marshal(res.Data)
		return string(body), nil
	case "lsp.diagnostics":
		res, err := c.m.diagnostics(ctx, raw)
		if err != nil {
			return "", err
		}
		body, _ := json.Marshal(res.Data)
		return string(body), nil
	}
	return "", fmt.Errorf("liveLSPCaller: unknown tool %q", name)
}

func productionRig(t *testing.T) (*Module, *hooks.Engine, func()) {
	t.Helper()
	m := New()

	if err := m.Init(context.Background(), map[string]any{"settle_seconds": 15.0}); err != nil {
		t.Fatalf("module init: %v", err)
	}
	caller := &liveLSPCaller{m: m}
	e := hooks.New(hooks.LSPDiagnoseHooks(), hooks.ActionDeps{Caller: caller})
	e.Async = false
	stop := func() {
		_ = m.Stop(context.Background())
	}
	return m, e, stop
}

func firingWrite(t *testing.T, e *hooks.Engine, absPath, content string) (effects hooks.FireResult, resultText string) {
	t.Helper()
	if err := os.WriteFile(absPath, []byte(content), 0o644); err != nil {
		t.Fatalf("seed file on disk: %v", err)
	}
	result := map[string]any{
		"text":   filepath.Base(absPath) + " written (+" + fmt.Sprintf("%d", len(content)) + " bytes)",
		"status": "completed",
	}
	effects = e.Fire(context.Background(), schema.HookEventToolEnd, nil, hooks.Payload{
		ToolName:   "filesystem.write",
		ToolArgs:   map[string]any{"path": absPath, "content": content},
		ToolResult: result,
	})
	resultText, _ = result["text"].(string)
	return effects, resultText
}

func TestProduction_BuggyEdit_FoldsDiagnosticsIntoToolResult(t *testing.T) {
	requireGopls(t)
	_, e, stop := productionRig(t)
	defer stop()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module probe\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	buggy := "package main\n\nfunc main() {\n\tvar x int = \"not an int\"\n\t_ = x\n}\n"

	effects, text := firingWrite(t, e, filepath.Join(dir, "main.go"), buggy)
	if !effects.Modified {
		t.Fatal("hook did not modify the tool result — diagnostics never reached the agent")
	}
	if !strings.Contains(text, "[lsp]") {
		t.Fatalf("tool result text missing [lsp] header:\n%s", text)
	}
	if !strings.Contains(text, "error") {
		t.Fatalf("expected an error diagnostic; got:\n%s", text)
	}
	t.Logf("OK — production text returned to the agent:\n%s", text)
}

func TestProduction_CleanEdit_StaysSilent(t *testing.T) {
	requireGopls(t)
	_, e, stop := productionRig(t)
	defer stop()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module probe\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	clean := "package main\n\nfunc main() {\n\tvar x = 42\n\t_ = x\n}\n"

	effects, text := firingWrite(t, e, filepath.Join(dir, "main.go"), clean)
	if effects.Modified {
		t.Fatalf("clean edit modified the tool result — noise on the agent loop:\n%s", text)
	}
	if len(effects.Injects) != 0 {
		t.Fatalf("clean edit injected %d message(s); want zero noise", len(effects.Injects))
	}
	if strings.Contains(text, "[lsp]") {
		t.Fatalf("clean edit produced an [lsp] line:\n%s", text)
	}
}

func TestProduction_CrossFileImport_ResolvedAtProjectRoot(t *testing.T) {
	requireGopls(t)
	_, e, stop := productionRig(t)
	defer stop()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module probe\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	helper := "package main\n\nfunc Add(a, b int) int { return a + b }\n"
	if err := os.WriteFile(filepath.Join(dir, "helper.go"), []byte(helper), 0o644); err != nil {
		t.Fatal(err)
	}
	main := "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(Add(1, 2))\n}\n"

	effects, text := firingWrite(t, e, filepath.Join(dir, "main.go"), main)
	if effects.Modified {
		t.Fatalf("cross-file CALL flagged as error — gopls saw main.go in isolation:\n%s", text)
	}

	broken := "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(Subtract(1, 2))\n}\n"
	effects2, text2 := firingWrite(t, e, filepath.Join(dir, "main.go"), broken)
	if !effects2.Modified {
		t.Fatalf("undefined cross-file ref was NOT flagged — false-negative path:\n%s", text2)
	}
	if !strings.Contains(strings.ToLower(text2), "undefined") && !strings.Contains(strings.ToLower(text2), "undeclared") {
		t.Fatalf("expected an undefined-name error, got:\n%s", text2)
	}
	t.Logf("OK — gopls resolved Add() cross-file AND flagged Subtract() as undefined")
}

func TestProduction_EditThenFix_DiagnosticsClearOnRepair(t *testing.T) {
	requireGopls(t)
	_, e, stop := productionRig(t)
	defer stop()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module probe\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mainPath := filepath.Join(dir, "main.go")

	buggy := "package main\nfunc main() { var x int = \"oops\"; _ = x }\n"
	effects1, text1 := firingWrite(t, e, mainPath, buggy)
	if !effects1.Modified || !strings.Contains(text1, "[lsp]") {
		t.Fatalf("first (buggy) write did not surface diagnostics:\n%s", text1)
	}

	fixed := "package main\nfunc main() { var x int = 42; _ = x }\n"
	effects2, text2 := firingWrite(t, e, mainPath, fixed)
	if effects2.Modified || strings.Contains(text2, "[lsp]") {
		t.Fatalf("second (fixed) write still surfaces diagnostics — stale state:\n%s", text2)
	}
	t.Logf("OK — buggy → reported; fixed → silent")
}

func TestProduction_UTF8ColumnAccuracy_AfterEmoji(t *testing.T) {
	requireGopls(t)
	_, e, stop := productionRig(t)
	defer stop()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module probe\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	src := "package main\n\nfunc main() {\n\t_ = \"💡 a tip\"\n\tvar x int = \"not int\"\n\t_ = x\n}\n"
	_, text := firingWrite(t, e, filepath.Join(dir, "main.go"), src)
	if !strings.Contains(text, "[lsp]") {
		t.Fatalf("no [lsp] block on a buggy UTF-8 file:\n%s", text)
	}

	if !strings.Contains(text, "L5:") {
		t.Fatalf("expected error on L5; got:\n%s", text)
	}
	t.Logf("OK — UTF-8 source produced correctly-located diagnostic")
}

func TestProduction_ConcurrentEditsAcrossFiles_NoCrossTalk(t *testing.T) {
	requireGopls(t)
	_, e, stop := productionRig(t)
	defer stop()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module probe\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	files := []struct {
		name    string
		content string
		wantBug bool
	}{
		{"a.go", "package main\nfunc a() { var x int = \"oops\"; _ = x }\n", true},
		{"b.go", "package main\nfunc b() int { return 42 }\n", false},
		{"c.go", "package main\nfunc c() { _ = unknownSymbol }\n", true},
		{"d.go", "package main\nfunc d() string { return \"ok\" }\n", false},
	}

	type result struct {
		name string
		text string
	}
	results := make([]result, len(files))
	var wg sync.WaitGroup
	var errCount atomic.Int32
	for i, f := range files {
		wg.Add(1)
		go func(i int, f struct {
			name    string
			content string
			wantBug bool
		}) {
			defer wg.Done()
			_, text := firingWrite(t, e, filepath.Join(dir, f.name), f.content)
			results[i] = result{name: f.name, text: text}

			ownHeader := "[lsp] " + f.name + " —"
			ownReported := strings.Contains(text, ownHeader)
			if ownReported != f.wantBug {
				errCount.Add(1)
				t.Logf("OWN-SECTION MISMATCH %s: own_reported=%v want=%v\n%s", f.name, ownReported, f.wantBug, text)
			}
		}(i, f)
	}
	wg.Wait()
	if errCount.Load() > 0 {
		t.Fatalf("%d file(s) reported their OWN state incorrectly under concurrent load", errCount.Load())
	}
	for _, r := range results {
		t.Logf("--- %s ---\n%s", r.name, r.text)
	}
}

func TestProduction_ColdStart_FirstEditWaitsAndSurfaces(t *testing.T) {
	requireGopls(t)
	_, e, stop := productionRig(t)
	defer stop()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module probe\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	buggy := "package main\nfunc main() { var x int = \"x\"; _ = x }\n"

	start := time.Now()
	effects, text := firingWrite(t, e, filepath.Join(dir, "main.go"), buggy)
	elapsed := time.Since(start)

	if !effects.Modified {
		t.Fatalf("cold-start edit lost its diagnostics; elapsed %v, text:\n%s", elapsed, text)
	}
	if elapsed > 20*time.Second {
		t.Fatalf("cold-start hook took %v — exceeded reasonable cold-start budget", elapsed)
	}
	t.Logf("OK — cold start surfaced diagnostics in %v", elapsed)
}
