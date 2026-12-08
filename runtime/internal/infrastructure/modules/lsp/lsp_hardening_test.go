package lsp

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestB9_FlexContent_RefusesObjectWithNoStringField(t *testing.T) {

	cases := []struct {
		name string
		body string
	}{
		{"array with bad object", `["good line", {"src": "x"}]`},
		{"object with no known key", `{"random": "x"}`},
		{"array with bool", `["a", true]`},
		{"array with number", `["a", 42]`},
		{"top-level number", `42`},
		{"top-level bool", `true`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var f flexContent
			err := f.UnmarshalJSON([]byte(tc.body))
			if err == nil {
				t.Fatalf("expected error for malformed input %q, got %q", tc.body, string(f))
			}
			if !strings.Contains(err.Error(), "lsp:") {
				t.Errorf("error should be lsp-prefixed for clarity: %v", err)
			}
		})
	}
}

func TestB9_FlexContent_StillAcceptsKnownShapes(t *testing.T) {

	cases := []struct {
		name string
		body string
		want string
	}{
		{"plain string", `"hello\nworld"`, "hello\nworld"},
		{"null", `null`, ""},
		{"line array (strings)", `["a", "b", "c"]`, "a\nb\nc"},
		{"line array (objects with text)", `[{"text":"a"},{"text":"b"}]`, "a\nb"},
		{"line array (objects with content)", `[{"content":"a"}]`, "a"},
		{"object with content", `{"content":"hello"}`, "hello"},
		{"object with body", `{"body":"hello"}`, "hello"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var f flexContent
			if err := f.UnmarshalJSON([]byte(tc.body)); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if string(f) != tc.want {
				t.Errorf("got %q, want %q", string(f), tc.want)
			}
		})
	}
}

func TestB6_CloseIsBounded(t *testing.T) {

	stdinR, stdinW := io.Pipe()
	stdoutR, stdoutW := io.Pipe()
	t.Cleanup(func() {
		_ = stdinR.Close()
		_ = stdoutR.Close()
		_ = stdoutW.Close()
	})

	c := newClientConn(stdinW, stdoutR, func(string, json.RawMessage) {})

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	c.close(ctx)
	elapsed := time.Since(start)
	if elapsed > 1*time.Second {
		t.Fatalf("close blocked for %v, want bounded by ctx (200ms + grace)", elapsed)
	}
	t.Logf("close returned in %v under a 200ms deadline", elapsed)
}

func TestB7_FIFOEvictionCapsTrackedFiles(t *testing.T) {
	ls := newLangServer("fake", t.TempDir())

	const overflow = 100
	for i := range maxTrackedFiles + overflow {
		key := keyForIndex(i)
		ls.mu.Lock()
		ls.trackFileLocked(key)
		ls.opened[key] = true
		ls.diags[key] = nil
		ls.content[key] = "x"
		ls.mu.Unlock()
	}
	ls.mu.Lock()
	defer ls.mu.Unlock()
	if got := len(ls.opened); got != maxTrackedFiles {
		t.Errorf("opened len = %d, want %d", got, maxTrackedFiles)
	}
	if got := len(ls.diags); got != maxTrackedFiles {
		t.Errorf("diags len = %d, want %d", got, maxTrackedFiles)
	}
	if got := len(ls.content); got != maxTrackedFiles {
		t.Errorf("content len = %d, want %d", got, maxTrackedFiles)
	}

	if _, ok := ls.opened[keyForIndex(overflow-1)]; ok {
		t.Error("oldest entry should have been evicted")
	}
	if _, ok := ls.opened[keyForIndex(maxTrackedFiles+overflow-1)]; !ok {
		t.Error("newest entry should be retained")
	}
}

func TestB8_FailedCooldownIsPurgedAfterElapsed(t *testing.T) {
	m := newManager(nil, time.Second)
	m.specs = []serverSpec{{
		name:        "fake",
		protocol:    "lsp",
		argv:        []string{"definitely-not-on-path-xyz"},
		extensions:  []string{".xyz"},
		rootMarkers: nil,
	}}

	const path = "/p/file.xyz"
	abs, _ := filepath.Abs(path)
	staleKey := "fake\x00" + filepath.Dir(abs)

	staleTimestamp := time.Now().Add(-2 * failCooldown)
	m.mu.Lock()
	m.failed[staleKey] = staleTimestamp
	m.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err := m.backendFor(ctx, path)
	if err == nil {
		t.Fatal("expected start to fail (bogus binary)")
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if ts, exists := m.failed[staleKey]; exists && ts.Equal(staleTimestamp) {
		t.Error("stale failed-entry survived lookup — lazy purge did not run")
	}
}

func TestB13_FindRoot_FallsBackToGitRoot(t *testing.T) {
	proj := t.TempDir()
	if err := os.MkdirAll(filepath.Join(proj, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(proj, "deep", "sub", "leaf")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(sub, "x.go")

	got := findRoot(file, []string{"go.mod"})
	if got != proj {
		t.Errorf("findRoot = %q, want %q (.git fallback)", got, proj)
	}
}

func TestB13_FindRoot_LanguageMarkerStillWinsOverVCS(t *testing.T) {
	proj := t.TempDir()
	if err := os.MkdirAll(filepath.Join(proj, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	inner := filepath.Join(proj, "services", "api")
	if err := os.MkdirAll(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inner, "go.mod"), []byte("module x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(inner, "main.go")

	got := findRoot(file, []string{"go.mod"})
	if got != inner {
		t.Errorf("findRoot = %q, want %q (closer go.mod beats outer .git)", got, inner)
	}
}

func TestB13_FindRoot_NoMarkerAnywhereStillFallsToFileDir(t *testing.T) {

	dir := t.TempDir()
	file := filepath.Join(dir, "x.go")
	got := findRoot(file, []string{"never.gonna.find.this"})
	if got != dir {
		t.Errorf("findRoot = %q, want %q (no marker anywhere → file's dir)", got, dir)
	}
}

func TestCrossPlatform_CacheKeyCaseFolding(t *testing.T) {
	a := cacheKey("file:///A/B")
	b := cacheKey("file:///a/b")
	switch runtime.GOOS {
	case "windows", "darwin":
		if a != b {
			t.Errorf("on %s cacheKey must fold case: %q vs %q", runtime.GOOS, a, b)
		}
	default:
		if a == b {
			t.Errorf("on %s cacheKey must preserve case: %q vs %q", runtime.GOOS, a, b)
		}
	}
}

func TestCrossPlatform_PathToURI_POSIXShape(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX-shape test does not apply on Windows")
	}
	got := pathToURI("/tmp/x.go")
	want := "file:///tmp/x.go"
	if got != want {
		t.Errorf("pathToURI(POSIX abs) = %q, want %q on %s", got, want, runtime.GOOS)
	}
	if got := pathToURI("/tmp/a b/x.go"); got != "file:///tmp/a%20b/x.go" {
		t.Errorf("pathToURI(space) = %q, want %%20 encoding", got)
	}
}

func TestB14_EveryBuiltinHasARoutableExtensionAndLanguageID(t *testing.T) {
	specs := builtinSpecs()
	if len(specs) < 20 {
		t.Fatalf("expected broad language coverage, got only %d builtin specs", len(specs))
	}
	seenLanguage := map[string]bool{}
	for _, sp := range specs {
		if len(sp.extensions) == 0 {
			t.Errorf("spec %q has no extensions — unroutable", sp.name)
			continue
		}
		for _, ext := range sp.extensions {
			lang := languageID("file" + ext)
			if lang == "plaintext" {
				t.Errorf("spec %q claims extension %q but languageID returns plaintext", sp.name, ext)
			}
			seenLanguage[lang] = true
		}
	}
	t.Logf("builtin coverage: %d specs spanning %d distinct languageIDs", len(specs), len(seenLanguage))
}

func TestB14_CommonExtensionsRouteToASpec(t *testing.T) {
	common := []string{
		".go", ".rs", ".c", ".cpp", ".h", ".hpp", ".py", ".ts", ".tsx", ".js",
		".jsx", ".java", ".kt", ".scala", ".cs", ".rb", ".php", ".sh", ".lua",
		".hs", ".ex", ".erl", ".ml", ".clj", ".elm", ".swift", ".dart",
		".html", ".css", ".json", ".yaml", ".md", ".tex", ".tf", ".nix",
	}
	m := newManager(builtinSpecs(), time.Second)
	missing := []string{}
	for _, ext := range common {
		if _, ok := m.specFor("/proj/file" + ext); !ok {
			missing = append(missing, ext)
		}
	}
	if len(missing) > 0 {
		t.Errorf("extensions with no builtin server: %v", missing)
	}
}

func keyForIndex(i int) string {
	return "file:///k/" + itoa(i)
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var buf [20]byte
	pos := len(buf)
	for i > 0 {
		pos--
		buf[pos] = byte('0' + i%10)
		i /= 10
	}
	return string(buf[pos:])
}
