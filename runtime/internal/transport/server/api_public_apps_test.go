package server

import (
	"net/http"
	"path/filepath"
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/appmgr"
)

func newPublicAppsHarness(t *testing.T) *appMgrHarness {
	t.Helper()
	h := newAppMgrHarness(t)
	h.mux.Get("/api/public/apps", h.daemon.publicListApps)
	h.mux.Get("/api/public/apps/{app_id}/manifest", h.daemon.publicGetManifest)
	return h
}

func installLocal(t *testing.T, h *appMgrHarness, appID string, opts appmgr.InstallOpts) {
	t.Helper()
	src := filepath.Join(t.TempDir(), appID)
	writeMinimalAppForHarness(t, src, appID)
	if _, err := h.daemon.appMgr.InstallWithOpts(t.Context(), src, "", opts); err != nil {
		t.Fatalf("install %s: %v", appID, err)
	}
}

func TestPublicApps_OnlyShowsRealBuiltinApps(t *testing.T) {
	h := newPublicAppsHarness(t)
	if _, err := h.daemon.appMgr.InstallWithOpts(t.Context(), "builtin://chat", "", appmgr.InstallOpts{}); err != nil {
		t.Fatalf("install builtin chat: %v", err)
	}
	installLocal(t, h, "my-hub-connector", appmgr.InstallOpts{Origin: appmgr.OriginHub})

	code, body := h.do(t, "GET", "/api/public/apps", "", nil)
	if code != http.StatusOK {
		t.Fatalf("list: %d body=%v", code, body)
	}
	data, _ := body["data"].([]any)
	if len(data) != 1 {
		t.Fatalf("expected exactly 1 public app, got %d: %+v", len(data), data)
	}
	got, _ := data[0].(map[string]any)
	if got["app_id"] != "chat" {
		t.Errorf("app_id = %v, want chat", got["app_id"])
	}
}

func TestPublicApps_ExcludesDebugAndOwnedApps(t *testing.T) {
	h := newPublicAppsHarness(t)
	if _, err := h.daemon.appMgr.InstallWithOpts(t.Context(), "builtin://chat", "", appmgr.InstallOpts{
		Visibility:  appmgr.VisibilityDebug,
		OwnerUserID: "alice",
	}); err != nil {
		t.Fatalf("install debug builtin: %v", err)
	}

	code, body := h.do(t, "GET", "/api/public/apps", "", nil)
	if code != http.StatusOK {
		t.Fatalf("list: %d body=%v", code, body)
	}
	if cnt, _ := body["count"].(float64); cnt != 0 {
		t.Errorf("count = %v, want 0", body["count"])
	}
}

func TestPublicApps_ManifestServedForBuiltin(t *testing.T) {
	h := newPublicAppsHarness(t)
	if _, err := h.daemon.appMgr.InstallWithOpts(t.Context(), "builtin://chat", "", appmgr.InstallOpts{}); err != nil {
		t.Fatalf("install builtin chat: %v", err)
	}

	code, body := h.do(t, "GET", "/api/public/apps/chat/manifest", "", nil)
	if code != http.StatusOK {
		t.Fatalf("manifest: %d body=%v", code, body)
	}
}

func TestPublicApps_ManifestHiddenForNonBuiltin(t *testing.T) {
	h := newPublicAppsHarness(t)
	installLocal(t, h, "my-hub-connector", appmgr.InstallOpts{Origin: appmgr.OriginHub})

	code, _ := h.do(t, "GET", "/api/public/apps/my-hub-connector/manifest", "", nil)
	if code != http.StatusNotFound {
		t.Errorf("code = %d, want 404 for a non-public app_id", code)
	}

	code, _ = h.do(t, "GET", "/api/public/apps/does-not-exist/manifest", "", nil)
	if code != http.StatusNotFound {
		t.Errorf("code = %d, want 404 for an unknown app_id", code)
	}
}

func TestPublicApps_WorksWithNoUserIDAtAll(t *testing.T) {
	h := newPublicAppsHarness(t)
	if _, err := h.daemon.appMgr.InstallWithOpts(t.Context(), "builtin://chat", "", appmgr.InstallOpts{}); err != nil {
		t.Fatalf("install builtin chat: %v", err)
	}

	if code, _ := h.do(t, "GET", "/api/public/apps", "", nil); code != http.StatusOK {
		t.Errorf("/api/public/apps with no user id = %d, want 200", code)
	}
}

func TestIsPubliclyVisible(t *testing.T) {
	cases := []struct {
		name string
		app  *appmgr.App
		want bool
	}{
		{"nil", nil, false},
		{"builtin source", &appmgr.App{Enabled: true, Source: "builtin://chat"}, true},
		{"disabled", &appmgr.App{Enabled: false, Source: "builtin://chat"}, false},
		{"local source", &appmgr.App{Enabled: true, Source: "/home/ada/my-app"}, false},
		{"hub source", &appmgr.App{Enabled: true, Source: "https://hub.tidert.dev/x"}, false},
		{"owned", &appmgr.App{Enabled: true, Source: "builtin://chat", OwnerUserID: "alice"}, false},
		{"debug", &appmgr.App{Enabled: true, Source: "builtin://chat", Visibility: appmgr.VisibilityDebug}, false},
		{"empty visibility", &appmgr.App{Enabled: true, Source: "builtin://chat", Visibility: ""}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := isPubliclyVisible(c.app); got != c.want {
				t.Errorf("isPubliclyVisible(%+v) = %v, want %v", c.app, got, c.want)
			}
		})
	}
}
