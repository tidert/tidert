package rag

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeDirIngester struct {
	failSources map[string]bool // source -> force an ingest error for this file
	calls       []string
}

func (f *fakeDirIngester) Ingest(_ context.Context, _, text, source string) (int, error) {
	f.calls = append(f.calls, source)
	if f.failSources[source] {
		return 0, errors.New("simulated backend failure")
	}
	return len(text) / 10, nil
}

func writeTestFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	return root
}

func TestIngestDir_AllFilesFail_ReportsAttemptedNotSilentZero(t *testing.T) {
	root := writeTestFiles(t, map[string]string{
		"a.md": "alpha content here",
		"b.md": "bravo content here",
	})
	ing := &fakeDirIngester{failSources: map[string]bool{"a.md": true, "b.md": true}}

	res, err := ingestDir(context.Background(), ing, "kb", root, true, 1000, nil)
	if err != nil {
		t.Fatalf("ingestDir: %v", err)
	}
	if res.attempted != 2 {
		t.Fatalf("attempted = %d, want 2", res.attempted)
	}
	if res.files != 0 {
		t.Fatalf("files = %d, want 0", res.files)
	}
	if len(res.failedPaths) != 2 {
		t.Fatalf("failedPaths = %v, want 2 entries", res.failedPaths)
	}
	// This is exactly the case that must never surface as files:0 with no
	// explanation: the caller (ingestDirectory) turns attempted>0 && files==0
	// into a fail(), verified separately by checking res fields here.
}

func TestIngestDir_PartialFailure_StillReportsWhatFailed(t *testing.T) {
	root := writeTestFiles(t, map[string]string{
		"ok.md":  "this one ingests fine",
		"bad.md": "this one fails to ingest",
	})
	ing := &fakeDirIngester{failSources: map[string]bool{"bad.md": true}}

	res, err := ingestDir(context.Background(), ing, "kb", root, true, 1000, nil)
	if err != nil {
		t.Fatalf("ingestDir: %v", err)
	}
	if res.files != 1 {
		t.Fatalf("files = %d, want 1", res.files)
	}
	if len(res.failedPaths) != 1 || !strings.Contains(res.failedPaths[0], "bad.md") {
		t.Fatalf("failedPaths = %v, want one entry mentioning bad.md", res.failedPaths)
	}
}

func TestIngestDir_AllSucceed_NoFailures(t *testing.T) {
	root := writeTestFiles(t, map[string]string{
		"one.md": "some content",
		"two.md": "some more content",
	})
	ing := &fakeDirIngester{}

	res, err := ingestDir(context.Background(), ing, "kb", root, true, 1000, nil)
	if err != nil {
		t.Fatalf("ingestDir: %v", err)
	}
	if res.files != 2 || len(res.failedPaths) != 0 {
		t.Fatalf("got files=%d failedPaths=%v, want files=2 no failures", res.files, res.failedPaths)
	}
}
