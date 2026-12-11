package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
)

func TestPutPreviewFileAcceptsContentB64PNG(t *testing.T) {
	_, bus, _, _, cleanup := setupBridge(t)
	defer cleanup()

	d := previewTestDaemon()
	d.sessionStore = bus
	d.logger = slog.New(slog.NewTextHandler(io.Discard, nil))

	const app, session = "excalidraw", "snap-b64"
	wd := t.TempDir()
	if _, err := bus.AppendDurable(context.Background(), sessionstore.Event{
		Type: sessionstore.EventSessionStarted, SessionID: session, AppID: app, UserID: "u",
		Meta: &sessionstore.MetaPayload{Workdir: wd},
	}); err != nil {
		t.Fatalf("seed workdir: %v", err)
	}

	png := []byte("\x89PNG\r\n\x1a\n" + "fake-png-body")
	body, _ := json.Marshal(map[string]string{
		"content_b64": base64.StdEncoding.EncodeToString(png),
	})
	req := httptest.NewRequest(http.MethodPut,
		"/api/apps/"+app+"/sessions/"+session+"/preview/files/snapshot.png?t="+d.previewToken(app, session),
		bytes.NewReader(body))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("app_id", app)
	rctx.URLParams.Add("session_id", session)
	rctx.URLParams.Add("*", "snapshot.png")
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))

	w := httptest.NewRecorder()
	d.putPreviewFile(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}

	got, err := os.ReadFile(filepath.Join(wd, "snapshot.png"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, png) {
		t.Fatalf("workdir bytes mismatch: got %q want %q", got, png)
	}
	if !bytes.HasPrefix(got, []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatal("file lost PNG magic — vision would not fire")
	}
}

func TestPutPreviewFileRejectsBadB64(t *testing.T) {
	_, bus, _, _, cleanup := setupBridge(t)
	defer cleanup()

	d := previewTestDaemon()
	d.sessionStore = bus
	d.logger = slog.New(slog.NewTextHandler(io.Discard, nil))

	const app, session = "excalidraw", "snap-bad"
	wd := t.TempDir()
	if _, err := bus.AppendDurable(context.Background(), sessionstore.Event{
		Type: sessionstore.EventSessionStarted, SessionID: session, AppID: app, UserID: "u",
		Meta: &sessionstore.MetaPayload{Workdir: wd},
	}); err != nil {
		t.Fatalf("seed workdir: %v", err)
	}

	body, _ := json.Marshal(map[string]string{"content_b64": "!!!not-b64!!!"})
	req := httptest.NewRequest(http.MethodPut,
		"/api/apps/"+app+"/sessions/"+session+"/preview/files/x.png?t="+d.previewToken(app, session),
		bytes.NewReader(body))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("app_id", app)
	rctx.URLParams.Add("session_id", session)
	rctx.URLParams.Add("*", "x.png")
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))

	w := httptest.NewRecorder()
	d.putPreviewFile(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status=%d, want 400", w.Code)
	}
}
