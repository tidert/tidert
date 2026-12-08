package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/agentrun"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
)

type slowOneShotInvoker struct {
	sleep time.Duration
	res   *agentrun.OneShotInvokeResult
}

func (f *slowOneShotInvoker) InvokeOneShot(ctx context.Context, _ agentrun.OneShotInvokeRequest) (*agentrun.OneShotInvokeResult, error) {
	select {
	case <-time.After(f.sleep):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return f.res, nil
}

func TestInvokeOneShotApp_SurvivesServerWriteTimeout(t *testing.T) {
	d := &Daemon{
		oneShot: &slowOneShotInvoker{
			sleep: 3 * time.Second,
			res:   &agentrun.OneShotInvokeResult{Content: "still here"},
		},
		appMgr: &fakeAppMgr{apps: map[string]*appmgr.RuntimeApp{
			"slow": {Meta: &appmgr.App{AppID: "slow", Enabled: true, OwnerUserID: "u1"}},
		}},
	}
	mux := chi.NewRouter()
	mux.Use(authMiddleware)
	mux.Post("/api/apps/{app_id}/invoke", d.invokeOneShotApp)

	srv := httptest.NewUnstartedServer(mux)
	srv.Config.WriteTimeout = 1 * time.Second
	srv.Start()
	defer srv.Close()

	req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/apps/slow/invoke",
		strings.NewReader(`{"input":"hi","timeout_seconds":5}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-User-ID", "u1")

	client := &http.Client{Timeout: 10 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		t.Fatalf("request must survive the server's 1s WriteTimeout since the handler extends its own write deadline: %v", err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status: %d %s", res.StatusCode, body)
	}
}
