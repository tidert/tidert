package preview

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/workdir"
	"github.com/tidert/tidert/runtime/internal/domain/tool"
)

func TestSnapshotWritesPNGAndReturnsVisionPart(t *testing.T) {
	t.Cleanup(func() { SetSnapshotBackend(SnapshotBackend{}) })

	root := t.TempDir()
	png := append([]byte("\x89PNG\r\n\x1a\n"), []byte("fake-vision-body")...)
	SetSnapshotBackend(SnapshotBackend{
		Resolve: func(appID, sessionID string) (SnapshotTarget, error) {
			if appID != "excalidraw" || sessionID != "s1" {
				t.Fatalf("unexpected identity %s/%s", appID, sessionID)
			}
			return SnapshotTarget{URL: "http://example.test/preview", Kind: "embed", SettleMs: 100}, nil
		},
		Capture: func(_ context.Context, target SnapshotTarget, format string) (CaptureResult, error) {
			if format != "png" {
				t.Fatalf("format=%q, want png", format)
			}
			if target.URL == "" {
				t.Fatal("empty URL")
			}
			return CaptureResult{Bytes: png, Mime: "image/png", Page: 1, PageCount: 1}, nil
		},
	})

	m := New()
	pp := workdir.NewPolicy(workdir.Options{Root: root, Home: t.TempDir()})
	ctx := workdir.WithPathPolicy(context.Background(), pp)
	ctx = tool.WithIdentity(ctx, tool.Identity{AppID: "excalidraw", SessionID: "s1", UserID: "u"})

	res, err := m.snapshot(ctx, json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Success {
		t.Fatalf("snapshot failed: %s", res.Error)
	}

	got, err := os.ReadFile(filepath.Join(root, "snapshot.png"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, png) {
		t.Fatalf("workdir png mismatch")
	}
	if !bytes.HasPrefix(got, []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatal("lost PNG magic")
	}
	ready, err := os.ReadFile(filepath.Join(root, "snapshot.ready"))
	if err != nil || len(bytes.TrimSpace(ready)) == 0 {
		t.Fatalf("snapshot.ready missing: %v %q", err, ready)
	}

	var sawImage bool
	for _, p := range res.OutputParts {
		if p.Kind == tool.OutputImage {
			sawImage = true
			if !bytes.Equal(p.Bytes, png) || p.Mime != "image/png" {
				t.Fatalf("bad vision part: mime=%s len=%d", p.Mime, len(p.Bytes))
			}
		}
	}
	if !sawImage {
		t.Fatal("expected OutputImage part for vision")
	}
}

func TestSnapshotRequiresBackend(t *testing.T) {
	t.Cleanup(func() { SetSnapshotBackend(SnapshotBackend{}) })
	SetSnapshotBackend(SnapshotBackend{}) // explicit empty

	m := New()
	pp := workdir.NewPolicy(workdir.Options{Root: t.TempDir(), Home: t.TempDir()})
	ctx := workdir.WithPathPolicy(context.Background(), pp)
	ctx = tool.WithIdentity(ctx, tool.Identity{AppID: "a", SessionID: "s", UserID: "u"})

	res, err := m.snapshot(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Success {
		t.Fatal("expected failure without backend")
	}
}

func TestSnapshotE2E_ThroughDaemonStyleCapture(t *testing.T) {
	// Simulates the production wiring: Resolve (URL) + Capture (bus→PNG) → tool.
	t.Cleanup(func() { SetSnapshotBackend(SnapshotBackend{}) })

	png := append([]byte("\x89PNG\r\n\x1a\n"), []byte("bus-png")...)
	SetSnapshotBackend(SnapshotBackend{
		Resolve: func(string, string) (SnapshotTarget, error) {
			return SnapshotTarget{URL: "http://daemon/preview", Kind: "html"}, nil
		},
		Capture: func(_ context.Context, target SnapshotTarget, format string) (CaptureResult, error) {
			if target.URL == "" || format != "png" {
				return CaptureResult{}, context.Canceled
			}
			return CaptureResult{Bytes: png, Mime: "image/png", Page: 1, PageCount: 1}, nil
		},
	})

	root := t.TempDir()
	pp := workdir.NewPolicy(workdir.Options{Root: root, Home: t.TempDir()})
	ctx := workdir.WithPathPolicy(context.Background(), pp)
	ctx = tool.WithIdentity(ctx, tool.Identity{AppID: "latex", SessionID: "e2e", UserID: "u"})

	res, err := New().snapshot(ctx, mustJSON(map[string]any{"path": "snapshot.png"}))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Success {
		t.Fatalf("%s", res.Error)
	}
	got, _ := os.ReadFile(filepath.Join(root, "snapshot.png"))
	if !bytes.Equal(got, png) {
		t.Fatal("png not written")
	}
}

func TestSnapshotRegistersTool(t *testing.T) {
	m := New()
	found := false
	for _, tl := range m.Tools() {
		if tl.Name == "snapshot" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("preview.snapshot tool not registered")
	}
}

func TestSnapshotMultipagePDF(t *testing.T) {
	t.Cleanup(func() { SetSnapshotBackend(SnapshotBackend{}) })

	root := t.TempDir()
	calls := 0
	SetSnapshotBackend(SnapshotBackend{
		Resolve: func(string, string) (SnapshotTarget, error) {
			return SnapshotTarget{URL: "http://daemon/main.pdf", Kind: "pdf"}, nil
		},
		Capture: func(_ context.Context, target SnapshotTarget, format string) (CaptureResult, error) {
			calls++
			if format != "png" {
				t.Fatalf("format=%q", format)
			}
			page := target.Page
			if page < 1 {
				page = 1
			}
			body := append([]byte("\x89PNG\r\n\x1a\n"), []byte(fmt.Sprintf("page-%d", page))...)
			return CaptureResult{Bytes: body, Mime: "image/png", Page: page, PageCount: 3}, nil
		},
	})

	pp := workdir.NewPolicy(workdir.Options{Root: root, Home: t.TempDir()})
	ctx := workdir.WithPathPolicy(context.Background(), pp)
	ctx = tool.WithIdentity(ctx, tool.Identity{AppID: "latex", SessionID: "mp", UserID: "u"})

	res, err := New().snapshot(ctx, mustJSON(map[string]any{"pages": "all", "max_pages": 4}))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Success {
		t.Fatalf("%s", res.Error)
	}
	if calls != 3 {
		t.Fatalf("captures=%d want 3", calls)
	}
	data, _ := res.Data.(map[string]any)
	if data["page_count"] != 3 {
		t.Fatalf("page_count=%v", data["page_count"])
	}
	for _, name := range []string{"snapshot.png", "snapshot-p1.png", "snapshot-p2.png", "snapshot-p3.png"} {
		if _, err := os.ReadFile(filepath.Join(root, name)); err != nil {
			t.Fatalf("missing %s: %v", name, err)
		}
	}
	var images int
	for _, p := range res.OutputParts {
		if p.Kind == tool.OutputImage {
			images++
		}
	}
	if images != 3 {
		t.Fatalf("vision images=%d want 3", images)
	}
}

func TestResolveSnapshotPages(t *testing.T) {
	list, all, err := resolveSnapshotPages("all", 0)
	if err != nil || !all || len(list) != 1 || list[0] != 1 {
		t.Fatalf("all: %v %v %v", list, all, err)
	}
	list, all, err = resolveSnapshotPages("1-3", 0)
	if err != nil || all || fmt.Sprint(list) != "[1 2 3]" {
		t.Fatalf("range: %v %v %v", list, all, err)
	}
	list, all, err = resolveSnapshotPages("1,3", 0)
	if err != nil || all || fmt.Sprint(list) != "[1 3]" {
		t.Fatalf("list: %v %v %v", list, all, err)
	}
	list, all, err = resolveSnapshotPages("", 2)
	if err != nil || all || fmt.Sprint(list) != "[2]" {
		t.Fatalf("page: %v %v %v", list, all, err)
	}
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}
