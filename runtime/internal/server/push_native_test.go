package server

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
)

// fakeFirebase stands for Google's token service and Firebase: it hands out a token and records each message sent.
func fakeFirebase(t *testing.T, gone string) (*httptest.Server, *[]map[string]any, *sync.Mutex) {
	t.Helper()
	var mu sync.Mutex
	var sent []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"access_token":"fake-access","token_type":"Bearer","expires_in":3600}`)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var msg map[string]any
		_ = json.Unmarshal(raw, &msg)
		m, _ := msg["message"].(map[string]any)
		if m["token"] == gone {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"status":"NOT_FOUND","details":[{"errorCode":"UNREGISTERED"}]}}`)
			return
		}
		if r.Header.Get("Authorization") != "Bearer fake-access" || !strings.Contains(r.URL.Path, "/projects/ava-test/") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mu.Lock()
		sent = append(sent, m)
		mu.Unlock()
		_, _ = io.WriteString(w, `{"name":"projects/ava-test/messages/1"}`)
	}))
	t.Cleanup(srv.Close)
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	creds, _ := json.Marshal(map[string]string{
		"type": "service_account", "project_id": "ava-test", "private_key_id": "k1",
		"private_key":  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"client_email": "push@ava-test.iam.gserviceaccount.com", "token_uri": srv.URL + "/token",
	})
	path := filepath.Join(t.TempDir(), "firebase.json")
	if err := os.WriteFile(path, creds, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FLUXRT_FCM_CREDENTIALS", path)
	old := fcmEndpoint
	fcmEndpoint = srv.URL + "/v1/projects/%s/messages:send"
	t.Cleanup(func() { fcmEndpoint = old })
	fcmAuth.Lock()
	fcmAuth.tokens, fcmAuth.path = nil, ""
	fcmAuth.Unlock()
	return srv, &sent, &mu
}

func TestNativePush_TheAvaAppOnAPhoneGetsTheAlertsThroughFirebase(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	if err := d.gdb.AutoMigrate(&models.OwnerAlert{}, &models.PushSubscription{}); err != nil {
		t.Fatal(err)
	}
	_, sent, mu := fakeFirebase(t, "token-uninstalled")
	h.mux.Group(func(r chi.Router) {
		r.Use(aliceIsAdmin)
		r.Use(authMiddleware)
		r.Post("/api/push/native", d.pushSubscribeNative)
	})
	if code, _ := h.do(t, "POST", "/api/push/native", "alice", map[string]any{"token": "x", "platform": "windows"}); code != http.StatusBadRequest {
		t.Fatal("only the Android or iPhone app subscribes this way")
	}
	tpl := map[string]string{"customer_asks_title": "Question de {customer}", "customer_asks": "{question}"}
	for _, tok := range []string{"token-android", "token-uninstalled"} {
		if code, _ := h.do(t, "POST", "/api/push/native", "alice", map[string]any{"token": tok, "platform": "android", "templates": tpl}); code != http.StatusCreated {
			t.Fatalf("the app on the owner's phone subscribes: %d", code)
		}
	}

	alert := models.OwnerAlert{ID: "a1", UserID: "alice", Kind: alertCustomerAsks, Reference: "ref-1"}
	if n := d.pushToDevices(alert, map[string]string{"customer": "Koffi", "question": "Vous livrez samedi ?"}, false); n != 1 {
		t.Fatalf("the alert reaches the app on the phone still holding it: %d", n)
	}
	mu.Lock()
	got := *sent
	mu.Unlock()
	if len(got) != 1 || got[0]["token"] != "token-android" {
		t.Fatalf("one message, to the right phone: %v", got)
	}
	note, _ := got[0]["notification"].(map[string]any)
	data, _ := got[0]["data"].(map[string]any)
	if note["title"] != "Question de Koffi" || note["body"] != "Vous livrez samedi ?" || data["url"] != "/?alert=a1" {
		t.Fatalf("the same words as everywhere, opening the alert when tapped: %v", got[0])
	}
	var left int64
	d.gdb.Model(&models.PushSubscription{}).Where("endpoint = ?", nativePushPrefix+"token-uninstalled").Count(&left)
	if left != 0 {
		t.Fatal("a phone where the app was removed is forgotten")
	}
	if err := d.sendNativePush(context.Background(), "token-android", "t", "b", "tag", "/"); err != nil {
		t.Fatal(err)
	}
}
