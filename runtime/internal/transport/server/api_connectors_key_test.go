package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/platform/brand"
)

func TestConnectKey_RelaysTheSignedInUsersKeyToTheHub(t *testing.T) {
	var got map[string]any
	var token string
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/connect/key" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		token = brand.Header(r.Header, "Service-Token")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &got)
		fields, _ := got["fields"].(map[string]any)
		if fields["secret_key"] != "good" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"key_rejected","message":"Evoliz refused these keys"}`))
			return
		}
		_, _ = w.Write([]byte(`{"connected":true}`))
	}))
	defer hub.Close()
	t.Setenv("FLUXRT_CONNECTORS_URL", hub.URL)
	t.Setenv("FLUXRT_CONNECTORS_SECRET", "svc-secret")
	d := &Daemon{}

	call := func(user, body string) (int, string) {
		req := httptest.NewRequest(http.MethodPost, "/api/connectors/connect-key", strings.NewReader(body))
		if user != "" {
			req = req.WithContext(context.WithValue(req.Context(), userKey{}, user))
		}
		rec := httptest.NewRecorder()
		d.connectorsConnectKey(rec, req)
		return rec.Code, rec.Body.String()
	}

	if code, _ := call("", `{"provider":"evoliz","fields":{"secret_key":"good"}}`); code != http.StatusUnauthorized {
		t.Fatalf("a signed-out caller connects nothing: %d", code)
	}
	if code, _ := call("alice", `{"provider":"evoliz","user_id":"mallory","fields":{"public_key":"pk","secret_key":"good"}}`); code != http.StatusBadRequest {
		t.Fatalf("a body naming another user is refused outright: %d", code)
	}
	code, body := call("alice", `{"provider":"evoliz","fields":{"public_key":"pk","secret_key":"good"}}`)
	if code != http.StatusOK || !strings.Contains(body, `"connected":true`) {
		t.Fatalf("connect: %d %s", code, body)
	}
	if got["user_id"] != "alice" || got["provider"] != "evoliz" || token != "svc-secret" {
		t.Fatalf("the key is stored for the signed-in user: %v token=%q", got, token)
	}
	code, body = call("alice", `{"provider":"evoliz","fields":{"public_key":"pk","secret_key":"bad"}}`)
	if code != http.StatusBadRequest || !strings.Contains(body, "Evoliz refused these keys") {
		t.Fatalf("a refused key comes back with the provider's words: %d %s", code, body)
	}
}
