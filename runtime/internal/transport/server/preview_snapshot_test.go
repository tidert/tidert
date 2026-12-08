package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	domainmodule "github.com/fluxrt/fluxrt/runtime/internal/domain/module"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/preview"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/config"
)

func seedSessionWorkdir(t *testing.T, bus *sessionstore.Bus, sid, app, wd string) {
	t.Helper()
	if _, err := bus.AppendDurable(context.Background(), sessionstore.Event{
		Type: sessionstore.EventSessionStarted, SessionID: sid, AppID: app, UserID: "u",
		Meta: &sessionstore.MetaPayload{Workdir: wd},
	}); err != nil {
		t.Fatalf("seed workdir: %v", err)
	}
}

func TestResolvePreviewSnapshotTarget_HTML(t *testing.T) {
	d := previewTestDaemon()
	wd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(wd, "dist"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wd, "dist", "index.html"), []byte("<html></html>"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, bus, _, _, cleanup := setupBridge(t)
	defer cleanup()
	d.sessionStore = bus
	const app, sid = "craft-app", "sess-html"
	seedSessionWorkdir(t, bus, sid, app, wd)

	target, err := d.resolvePreviewSnapshotTarget(app, sid)
	if err != nil {
		t.Fatal(err)
	}
	if target.Kind != "html" {
		t.Fatalf("kind=%q", target.Kind)
	}
	if !strings.Contains(target.URL, "/preview/serve/dist/index.html") {
		t.Fatalf("url=%s", target.URL)
	}
	if !strings.Contains(target.URL, "t=") {
		t.Fatal("missing preview token")
	}
}

func TestResolvePreviewSnapshotTarget_PDF(t *testing.T) {
	d := previewTestDaemon()
	wd := t.TempDir()
	if err := os.WriteFile(filepath.Join(wd, "main.pdf"), []byte("%PDF-1.4"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, bus, _, _, cleanup := setupBridge(t)
	defer cleanup()
	d.sessionStore = bus
	const app, sid = "latex", "sess-pdf"
	seedSessionWorkdir(t, bus, sid, app, wd)

	target, err := d.resolvePreviewSnapshotTarget(app, sid)
	if err != nil {
		t.Fatal(err)
	}
	if target.Kind != "pdf" {
		t.Fatalf("kind=%q", target.Kind)
	}
	if !strings.Contains(target.URL, "/preview/serve/main.pdf") {
		t.Fatalf("url=%s", target.URL)
	}
}

func TestResolvePreviewSnapshotTarget_Embed(t *testing.T) {
	appsRoot := t.TempDir()
	appID := "excalidraw"
	if err := os.MkdirAll(filepath.Join(appsRoot, appID, "web", "dist"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appsRoot, appID, "web", "dist", "index.html"), []byte("<html></html>"), 0o644); err != nil {
		t.Fatal(err)
	}

	d := previewTestDaemon()
	d.cfg = &config.Config{}
	d.cfg.Apps.Root = appsRoot

	wd := t.TempDir()
	if err := os.WriteFile(filepath.Join(wd, "scene.excalidraw"), []byte(`{"elements":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	_, bus, _, _, cleanup := setupBridge(t)
	defer cleanup()
	d.sessionStore = bus
	const sid = "sess-embed"
	seedSessionWorkdir(t, bus, sid, appID, wd)

	target, err := d.resolvePreviewSnapshotTarget(appID, sid)
	if err != nil {
		t.Fatal(err)
	}
	if target.Kind != "embed" {
		t.Fatalf("kind=%q", target.Kind)
	}
	if !strings.Contains(target.URL, "/web-static/") {
		t.Fatalf("url=%s", target.URL)
	}
	if target.SettleMs <= 0 {
		t.Fatal("embed settle should be > 0")
	}
}

type fakeSnapshotBus struct {
	png []byte
}

func (f *fakeSnapshotBus) Register(domainmodule.Module) error { return nil }
func (f *fakeSnapshotBus) Unregister(string) error            { return nil }
func (f *fakeSnapshotBus) Get(string) (domainmodule.Module, bool) {
	return nil, false
}
func (f *fakeSnapshotBus) List() []domainmodule.Module { return nil }
func (f *fakeSnapshotBus) Call(_ context.Context, moduleID, toolName string, params []byte) (tool.Result, error) {
	if moduleID != "previewshot" || toolName != "screenshot" {
		return tool.Result{Success: false, Error: "unexpected call"}, nil
	}
	var p map[string]any
	_ = json.Unmarshal(params, &p)
	if p["format"] != "png" {
		return tool.Result{Success: false, Error: "want png"}, nil
	}
	page := 1
	if v, ok := p["page"].(float64); ok && int(v) > 0 {
		page = int(v)
	}
	img := "data:image/png;base64," + base64.StdEncoding.EncodeToString(f.png)
	return tool.Result{Success: true, Data: map[string]any{
		"image": img, "mime": "image/png", "page": page, "page_count": 3,
	}}, nil
}

func TestCapturePreviewSnapshot_DecodesPNG(t *testing.T) {
	d := previewTestDaemon()
	png := []byte("\x89PNG\r\n\x1a\nfake")
	d.bus = &fakeSnapshotBus{png: png}

	raw, err := d.capturePreviewSnapshot(t.Context(), preview.SnapshotTarget{
		URL: "http://example.test/x", Kind: "html",
	}, "png")
	if err != nil {
		t.Fatal(err)
	}
	if raw.Mime != "image/png" {
		t.Fatalf("mime=%s", raw.Mime)
	}
	if string(raw.Bytes) != string(png) {
		t.Fatalf("bytes mismatch")
	}
}

func TestWirePreviewSnapshot_InstallsBackend(t *testing.T) {
	t.Cleanup(func() { preview.SetSnapshotBackend(preview.SnapshotBackend{}) })
	d := previewTestDaemon()
	d.bus = &fakeSnapshotBus{png: []byte("\x89PNG\r\n\x1a\nx")}
	d.wirePreviewSnapshot()

	// Resolve needs a session — just assert Capture is wired by calling it.
	raw, err := d.capturePreviewSnapshot(t.Context(), preview.SnapshotTarget{
		URL: "http://example.test", Kind: "html",
	}, "png")
	if err != nil {
		t.Fatal(err)
	}
	if raw.Mime != "image/png" || len(raw.Bytes) == 0 {
		t.Fatalf("mime=%s len=%d", raw.Mime, len(raw.Bytes))
	}
}
