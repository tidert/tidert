package server

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

func TestMetaConnect_ABusinessKeepsItsWhatsAppBusinessAppWhenItConnectsTheSameNumber(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	if err := d.gdb.AutoMigrate(&models.WhatsAppLine{}, &models.UserAppSecret{}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var calls []string
	graph := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path)
		mu.Unlock()
		switch {
		case r.URL.Path == "/oauth/access_token":
			_, _ = io.WriteString(w, `{"access_token":"biz-token"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/waba-2/phone_numbers":
			_, _ = io.WriteString(w, `{"data":[{"id":"777"}]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/777":
			_, _ = io.WriteString(w, `{"display_phone_number":"+33 7 67 38 59 83","verified_name":"TideRT","platform_type":"NOT_APPLICABLE","status":"CONNECTED"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/waba-2/subscribed_apps":
			_, _ = io.WriteString(w, `{"success":true}`)
		default:
			w.WriteHeader(400)
			_, _ = io.WriteString(w, `{"error":{"message":"unexpected"}}`)
		}
	}))
	defer graph.Close()
	t.Setenv("WHATSAPP_API_BASE", graph.URL)
	t.Setenv("META_APP_ID", "1382404557415980")
	t.Setenv("META_APP_SECRET", "app-secret")
	t.Setenv("META_WA_CONFIG_ID", "cfg-wa")
	h.mux.Group(func(r chi.Router) {
		r.Use(authMiddleware)
		r.Post("/api/meta/whatsapp/finish", d.metaWhatsAppFinish)
	})

	if code, _ := h.do(t, "POST", "/api/meta/whatsapp/finish", "alice", map[string]any{"code": "wa-code", "waba_id": "waba-2", "app_id": "ava"}); code != 400 {
		t.Fatalf("a plain signup still needs the number: %d", code)
	}
	code, out := h.do(t, "POST", "/api/meta/whatsapp/finish", "alice", map[string]any{"code": "wa-code", "waba_id": "waba-2", "app_id": "ava", "coexistence": true})
	if code != 200 {
		t.Fatalf("the app's number is connected: %d %v", code, out)
	}
	mu.Lock()
	joined := strings.Join(calls, "\n")
	mu.Unlock()
	if strings.Contains(joined, "/register") || !strings.Contains(joined, "POST /waba-2/subscribed_apps") {
		t.Fatalf("the number stays in the WhatsApp Business app: never registered again, only subscribed: %s", joined)
	}
	var wl models.WhatsAppLine
	d.gdb.Where("phone_number_id = ?", "777").First(&wl)
	if wl.Via != viaMeta || wl.Number != "+33 7 67 38 59 83" || wl.Problem != "" || !wl.Enabled {
		t.Fatalf("the line works without a problem flag: %+v", wl)
	}
}

func TestMetaConnect_ABusinessConnectsItsPageDirectlyAndMessagesReachItThroughTheAppWebhook(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	if err := d.gdb.AutoMigrate(&models.MetaPage{}, &models.MetaThread{}, &models.WhatsAppSeen{}, &models.UserAppSecret{}, &models.Customer{}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	subscribed := []string{}
	graph := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		q := r.URL.Query()
		switch {
		case r.URL.Path == "/oauth/access_token" && q.Get("code") == "the-code" && q.Get("client_secret") == "app-secret":
			_, _ = io.WriteString(w, `{"access_token":"short"}`)
		case r.URL.Path == "/oauth/access_token" && q.Get("grant_type") == "fb_exchange_token" && q.Get("fb_exchange_token") == "short":
			_, _ = io.WriteString(w, `{"access_token":"long"}`)
		case r.URL.Path == "/me/accounts" && q.Get("access_token") == "long":
			_, _ = io.WriteString(w, `{"data":[{"id":"111","name":"Maison Awa","access_token":"tok-111","instagram_business_account":{"id":"ig-9","username":"awa.maison"}},{"id":"222","name":"Autre page","access_token":"tok-222"}]}`)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/subscribed_apps") && r.Header.Get("Authorization") == "Bearer tok-111":
			subscribed = append(subscribed, r.URL.Path+"?"+r.URL.RawQuery)
			_, _ = io.WriteString(w, `{"success":true}`)
		default:
			w.WriteHeader(400)
			_, _ = io.WriteString(w, `{"error":{"message":"unexpected `+r.URL.Path+`"}}`)
		}
	}))
	defer graph.Close()
	t.Setenv("WHATSAPP_API_BASE", graph.URL)
	t.Setenv("META_APP_ID", "1382404557415980")
	t.Setenv("META_APP_SECRET", "app-secret")
	t.Setenv("META_WEBHOOK_VERIFY_TOKEN", "hook-verify")
	d.cfg.Server.WebBaseURL = "https://app.example.com"
	h.mux.Group(func(r chi.Router) {
		r.Use(authMiddleware)
		r.Get("/api/meta/pages", d.listMetaPages)
		r.Post("/api/meta/connect", d.metaConnectStart)
		r.Get("/api/meta/connect/pick", d.metaConnectPick)
		r.Post("/api/meta/connect/finish", d.metaConnectFinish)
	})
	h.mux.Get("/api/public/meta/app", d.metaAppVerify)
	h.mux.Post("/api/public/meta/app", d.metaAppInbound)
	h.mux.Get("/api/public/meta/callback", d.metaCallback)
	if _, out := h.do(t, "GET", "/api/meta/pages", "alice", nil); out["connect_direct"] != true {
		t.Fatal("the business is told it can connect directly")
	}
	if code, _ := h.do(t, "POST", "/api/meta/connect", "alice", map[string]any{"return_to": "https://evil.example/x"}); code != 400 {
		t.Fatal("Facebook only sends the owner back to our site")
	}
	_, out := h.do(t, "POST", "/api/meta/connect", "alice", map[string]any{"app_id": "ava", "return_to": "https://app.example.com/settings"})
	login, _ := url.Parse(out["url"].(string))
	lq := login.Query()
	if lq.Get("client_id") != "1382404557415980" || lq.Get("redirect_uri") != d.publicAPIBase()+"/api/public/meta/callback" || !strings.Contains(lq.Get("scope"), "pages_messaging") || lq.Get("state") == "" {
		t.Fatalf("the owner is sent to Facebook's login with our app and its permissions: %s", out["url"])
	}
	call := func(target string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.mux.ServeHTTP(rec, httptest.NewRequest("GET", target, nil))
		return rec
	}
	if rec := call("/api/public/meta/callback?code=the-code&state=forged." + "x"); !strings.HasPrefix(rec.Header().Get("Location"), "https://app.example.com") || strings.Contains(rec.Header().Get("Location"), "meta_pick") {
		t.Fatal("a forged state connects nothing")
	}
	rec := call("/api/public/meta/callback?code=the-code&state=" + url.QueryEscape(lq.Get("state")))
	back, _ := url.Parse(rec.Header().Get("Location"))
	nonce := back.Query().Get("meta_pick")
	if rec.Code != http.StatusFound || back.Host != "app.example.com" || nonce == "" {
		t.Fatalf("with two Pages the owner comes back to choose one: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if code, _ := h.do(t, "GET", "/api/meta/connect/pick?nonce="+nonce, "bob", nil); code != 404 {
		t.Fatal("another user cannot see the owner's Pages")
	}
	_, out = h.do(t, "GET", "/api/meta/connect/pick?nonce="+nonce, "alice", nil)
	pages, _ := out["pages"].([]any)
	if len(pages) != 2 || strings.Contains(fmtAny(out), "tok-") {
		t.Fatalf("the owner sees their Pages, never their tokens: %v", out)
	}
	code, out := h.do(t, "POST", "/api/meta/connect/finish", "alice", map[string]any{"nonce": nonce, "page_id": "111"})
	pg, _ := out["page"].(map[string]any)
	if code != 200 || pg["page_name"] != "Maison Awa" || pg["instagram_username"] != "awa.maison" || pg["via"] != viaMeta {
		t.Fatalf("the chosen Page and its Instagram are connected directly: %d %v", code, out)
	}
	if len(subscribed) != 1 || !strings.Contains(subscribed[0], "/111/subscribed_apps") || !strings.Contains(subscribed[0], "messages") {
		t.Fatalf("the Page is subscribed to our app's messages: %v", subscribed)
	}

	if rec := call("/api/public/meta/app?hub.mode=subscribe&hub.verify_token=hook-verify&hub.challenge=42"); rec.Body.String() != "42" {
		t.Fatal("Meta's webhook check is answered")
	}
	if rec := call("/api/public/meta/app?hub.mode=subscribe&hub.verify_token=wrong&hub.challenge=42"); rec.Code != 403 {
		t.Fatal("a wrong verify token is refused")
	}
	post := func(secret string, payload any) int {
		raw, _ := json.Marshal(payload)
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(raw)
		req := httptest.NewRequest("POST", "/api/public/meta/app", bytes.NewReader(raw))
		req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		rec := httptest.NewRecorder()
		h.mux.ServeHTTP(rec, req)
		return rec.Code
	}
	msg := map[string]any{"object": "page", "entry": []any{map[string]any{"id": "111", "messaging": []any{map[string]any{
		"sender": map[string]any{"id": "psid-1"}, "recipient": map[string]any{"id": "111"}, "message": map[string]any{"mid": "m1", "text": "Bonjour, vous avez des robes ?"}}}}}}
	if post("wrong", msg) != 403 {
		t.Fatal("an event not signed with our app secret is refused")
	}
	if post("app-secret", msg) != 200 {
		t.Fatal("Meta's event is accepted")
	}
	var th models.MetaThread
	for i := 0; i < 300; i++ {
		if d.gdb.Where("customer = ?", "psid-1").Limit(1).Find(&th); th.ID != "" && d.sessionLength(th.SessionID) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	var page models.MetaPage
	d.gdb.First(&page, "id = ?", th.PageID)
	if th.ID == "" || page.PageID != "111" || th.Platform != platformMessenger {
		t.Fatalf("the customer's message reaches the business of that Page: %+v", th)
	}
}

func TestMetaConnect_ABusinessConnectsItsWhatsAppNumberDirectlyThroughEmbeddedSignup(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	if err := d.gdb.AutoMigrate(&models.WhatsAppLine{}, &models.WhatsAppThread{}, &models.WhatsAppSeen{}, &models.UserAppSecret{}, &models.Customer{}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var calls []string
	graph := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path)
		mu.Unlock()
		switch {
		case r.URL.Path == "/oauth/access_token" && r.URL.Query().Get("code") == "wa-code":
			_, _ = io.WriteString(w, `{"access_token":"biz-token"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/555" && r.Header.Get("Authorization") == "Bearer biz-token":
			_, _ = io.WriteString(w, `{"display_phone_number":"+225 07 07 07 07 07","verified_name":"Maison Awa"}`)
		case r.Method == http.MethodPost && (r.URL.Path == "/waba-1/subscribed_apps" || r.URL.Path == "/555/register") && r.Header.Get("Authorization") == "Bearer biz-token":
			_, _ = io.WriteString(w, `{"success":true}`)
		default:
			w.WriteHeader(400)
			_, _ = io.WriteString(w, `{"error":{"message":"unexpected"}}`)
		}
	}))
	defer graph.Close()
	t.Setenv("WHATSAPP_API_BASE", graph.URL)
	t.Setenv("META_APP_ID", "1382404557415980")
	t.Setenv("META_APP_SECRET", "app-secret")
	h.mux.Group(func(r chi.Router) {
		r.Use(authMiddleware)
		r.Get("/api/meta/whatsapp/config", d.metaWhatsAppConfig)
		r.Post("/api/meta/whatsapp/finish", d.metaWhatsAppFinish)
	})
	h.mux.Post("/api/public/meta/app", d.metaAppInbound)

	if _, out := h.do(t, "GET", "/api/meta/whatsapp/config", "alice", nil); out["available"] != false {
		t.Fatal("without the signup configuration there is no direct WhatsApp")
	}
	t.Setenv("META_WA_CONFIG_ID", "cfg-wa")
	if _, out := h.do(t, "GET", "/api/meta/whatsapp/config", "alice", nil); out["available"] != true || out["config_id"] != "cfg-wa" || out["app_id"] != "1382404557415980" {
		t.Fatalf("with the operator's Meta app configured, the signup gets what it needs: %v", out)
	}
	code, out := h.do(t, "POST", "/api/meta/whatsapp/finish", "alice", map[string]any{"code": "wa-code", "waba_id": "waba-1", "phone_number_id": "555", "app_id": "ava"})
	line, _ := out["line"].(map[string]any)
	if code != 200 || line == nil {
		t.Fatalf("the number is connected: %d %v", code, out)
	}
	mu.Lock()
	joined := strings.Join(calls, "\n")
	mu.Unlock()
	if !strings.Contains(joined, "POST /waba-1/subscribed_apps") || !strings.Contains(joined, "POST /555/register") {
		t.Fatalf("the WhatsApp account is subscribed to our app and the number registered: %s", joined)
	}
	var wl models.WhatsAppLine
	d.gdb.Where("phone_number_id = ?", "555").First(&wl)
	if wl.Via != viaMeta || wl.Number != "+225 07 07 07 07 07" {
		t.Fatalf("the number is connected through Meta: %+v", wl)
	}

	raw, _ := json.Marshal(map[string]any{"object": "whatsapp_business_account", "entry": []any{map[string]any{"id": "waba-1", "changes": []any{map[string]any{"field": "messages", "value": map[string]any{
		"metadata": map[string]any{"phone_number_id": "555"},
		"contacts": []any{map[string]any{"wa_id": "2250505050505", "profile": map[string]any{"name": "Koffi"}}},
		"messages": []any{map[string]any{"id": "wamid.1", "from": "2250505050505", "type": "text", "text": map[string]any{"body": "Bonsoir, le pagne bleu est dispo ?"}}}}}}}}})
	mac := hmac.New(sha256.New, []byte("app-secret"))
	mac.Write(raw)
	req := httptest.NewRequest("POST", "/api/public/meta/app", bytes.NewReader(raw))
	req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	rec := httptest.NewRecorder()
	h.mux.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatal("the WhatsApp event is accepted")
	}
	var th models.WhatsAppThread
	for i := 0; i < 300; i++ {
		if d.gdb.Where("customer = ?", "2250505050505").Limit(1).Find(&th); th.ID != "" && d.sessionLength(th.SessionID) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if th.LineID != wl.ID {
		t.Fatalf("Koffi's WhatsApp message reaches the business of that number: %+v", th)
	}
}
