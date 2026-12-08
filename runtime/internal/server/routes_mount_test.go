package server

import (
	"io"
	"log/slog"
	"net/http"
	"testing"

	"github.com/go-chi/chi/v5"

	transport "github.com/fluxrt/fluxrt/runtime/internal/adapters/transport/http"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/config"
)

func TestMountAPI_MountsAppRoutesBehindTheAuthenticatedGroup(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	d := previewTestDaemon()
	d.cfg = &config.Config{}
	d.logger = logger
	d.httpSrv = transport.New(transport.Options{}, logger)
	d.MountAPI()
	core := []string{"GET /v1/knowledge", "GET /api/apps/{app_id}/channel/main"}
	app := []string{"GET /api/boards", "POST /api/public/forms/{slug}", "GET /api/automations/schedules", "GET /v1/boards"}
	mounted := map[string]bool{}
	_ = chi.Walk(d.httpSrv.Router(), func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		mounted[method+" "+route] = true
		return nil
	})
	want := map[string]bool{}
	for _, r := range core {
		want[r] = true
	}
	withApp := len(authedRouteMounts) > 0
	for _, r := range app {
		want[r] = withApp
	}
	for route, expected := range want {
		if mounted[route] != expected {
			t.Errorf("%s mounted = %v, want %v", route, mounted[route], expected)
		}
	}
}
