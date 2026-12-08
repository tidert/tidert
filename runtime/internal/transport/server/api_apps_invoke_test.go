package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/agentrun"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
)

type fakeOneShotInvoker struct {
	res *agentrun.OneShotInvokeResult
	err error
}

func (f *fakeOneShotInvoker) InvokeOneShot(_ context.Context, _ agentrun.OneShotInvokeRequest) (*agentrun.OneShotInvokeResult, error) {
	return f.res, f.err
}

func newInvokeTestMux(oneShot agentrun.OneShotInvoker) *chi.Mux {
	// "u1" matches the X-User-ID header doInvoke always sends, so every
	// registered app is owned-and-visible to the caller these tests use -
	// the authorization gate itself is covered separately by
	// TestInvokeOneShotApp_NotVisibleToOtherUser below.
	apps := map[string]*appmgr.RuntimeApp{}
	for _, id := range []string{"translator", "chatty", "slow", "private"} {
		owner := "u1"
		if id == "private" {
			owner = "someone-else"
		}
		apps[id] = &appmgr.RuntimeApp{Meta: &appmgr.App{AppID: id, Enabled: true, OwnerUserID: owner}}
	}
	d := &Daemon{oneShot: oneShot, appMgr: &fakeAppMgr{apps: apps}}
	mux := chi.NewRouter()
	mux.Use(authMiddleware)
	mux.Post("/api/apps/{app_id}/invoke", d.invokeOneShotApp)
	return mux
}

func doInvoke(mux *chi.Mux, appID string, body map[string]any) *httptest.ResponseRecorder {
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/api/apps/"+appID+"/invoke", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-User-ID", "u1")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestInvokeOneShotApp_Success(t *testing.T) {
	mux := newInvokeTestMux(&fakeOneShotInvoker{res: &agentrun.OneShotInvokeResult{Content: "hello back"}})
	rec := doInvoke(mux, "translator", map[string]any{"input": "hi"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status: %d %s", rec.Code, rec.Body)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["output"] != "hello back" {
		t.Errorf("output: %+v", body)
	}
}

func TestInvokeOneShotApp_NotFound(t *testing.T) {
	mux := newInvokeTestMux(&fakeOneShotInvoker{err: agentrun.ErrOneShotAppNotFound})
	rec := doInvoke(mux, "missing", map[string]any{"input": "hi"})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status: %d %s", rec.Code, rec.Body)
	}
}

func TestInvokeOneShotApp_NotOneShot(t *testing.T) {
	mux := newInvokeTestMux(&fakeOneShotInvoker{err: agentrun.ErrOneShotNotOneShotMode})
	rec := doInvoke(mux, "chatty", map[string]any{"input": "hi"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status: %d %s", rec.Code, rec.Body)
	}
}

func TestInvokeOneShotApp_InputRequired(t *testing.T) {
	mux := newInvokeTestMux(&fakeOneShotInvoker{err: agentrun.ErrOneShotInputRequired})
	rec := doInvoke(mux, "translator", map[string]any{})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status: %d %s", rec.Code, rec.Body)
	}
}

func TestInvokeOneShotApp_Timeout(t *testing.T) {
	mux := newInvokeTestMux(&fakeOneShotInvoker{err: context.DeadlineExceeded})
	rec := doInvoke(mux, "slow", map[string]any{"input": "hi"})
	if rec.Code != http.StatusGatewayTimeout {
		t.Fatalf("status: %d %s", rec.Code, rec.Body)
	}
}

// A caller must not be able to invoke a one-shot app they can't see (not the
// owner, no team share) - the HTTP handler must gate this itself, since the
// runtime layer has no notion of the caller's identity beyond what it's told.
func TestInvokeOneShotApp_NotVisibleToOtherUser(t *testing.T) {
	mux := newInvokeTestMux(&fakeOneShotInvoker{res: &agentrun.OneShotInvokeResult{Content: "should not run"}})
	rec := doInvoke(mux, "private", map[string]any{"input": "hi"})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status: %d %s", rec.Code, rec.Body)
	}
}
