package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

func TestMetaConnect_APageIsNeverConnectedWithoutThePermissionsItNeeds(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	if err := d.gdb.AutoMigrate(&models.MetaPage{}, &models.UserAppSecret{}); err != nil {
		t.Fatal(err)
	}
	perms := ""
	graph := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case r.URL.Path == "/oauth/access_token" && q.Get("code") != "":
			_, _ = io.WriteString(w, `{"access_token":"short"}`)
		case r.URL.Path == "/oauth/access_token":
			_, _ = io.WriteString(w, `{"access_token":"long"}`)
		case r.URL.Path == "/me/permissions":
			_, _ = io.WriteString(w, perms)
		case r.URL.Path == "/me/accounts":
			_, _ = io.WriteString(w, `{"data":[{"id":"111","name":"Maison Awa","access_token":"tok-111","instagram_business_account":{"id":"ig-9","username":"awa.maison"}}]}`)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/subscribed_apps"):
			_, _ = io.WriteString(w, `{"success":true}`)
		default:
			w.WriteHeader(400)
		}
	}))
	defer graph.Close()
	t.Setenv("WHATSAPP_API_BASE", graph.URL)
	t.Setenv("META_APP_ID", "1382404557415980")
	t.Setenv("META_APP_SECRET", "app-secret")
	d.cfg.Server.WebBaseURL = "https://app.example.com"
	h.mux.Group(func(r chi.Router) {
		r.Use(authMiddleware)
		r.Post("/api/meta/connect", d.metaConnectStart)
	})
	h.mux.Get("/api/public/meta/callback", d.metaCallback)
	connect := func() *url.URL {
		_, out := h.do(t, "POST", "/api/meta/connect", "alice", map[string]any{"app_id": "ava", "return_to": "https://app.example.com/settings"})
		login, _ := url.Parse(out["url"].(string))
		rec := httptest.NewRecorder()
		h.mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/public/meta/callback?code=c&state="+url.QueryEscape(login.Query().Get("state")), nil))
		back, _ := url.Parse(rec.Header().Get("Location"))
		return back
	}

	perms = `{"data":[{"permission":"pages_show_list","status":"granted"},{"permission":"pages_messaging","status":"declined"},{"permission":"instagram_manage_messages","status":"granted"}]}`
	if back := connect(); back.Query().Get("meta") != "no_messages" {
		t.Fatalf("without the right to answer messages the page is not connected: %s", back)
	}
	var n int64
	d.gdb.Model(&models.MetaPage{}).Where("user_id = ?", "alice").Count(&n)
	if n != 0 {
		t.Fatal("nothing is saved")
	}

	perms = `{"data":[{"permission":"pages_messaging","status":"granted"},{"permission":"instagram_manage_messages","status":"declined"}]}`
	if back := connect(); back.Query().Get("meta") != "connected_no_instagram" {
		t.Fatalf("the owner is told Instagram is not connected: %s", back)
	}
	var page models.MetaPage
	d.gdb.Where("user_id = ? AND page_id = ?", "alice", "111").First(&page)
	if page.ID == "" || page.InstagramID != "" {
		t.Fatalf("Facebook is connected, Instagram is not shown as connected: %+v", page)
	}
}
