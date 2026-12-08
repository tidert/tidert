package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/platform/config"
)

func TestRememberUserAccessToken_KeepsTheFreshestValidToken(t *testing.T) {
	gatewayAccessCache.Delete("u-remember")
	d := &Daemon{}
	rememberUserAccessToken("u-remember", "old", time.Now().Add(10*time.Minute))
	rememberUserAccessToken("u-remember", "fresh", time.Now().Add(20*time.Minute))
	rememberUserAccessToken("u-remember", "older", time.Now().Add(5*time.Minute))
	rememberUserAccessToken("u-remember", "expiring", time.Now().Add(30*time.Second))
	if got, _ := d.accessTokenForUser(context.Background(), "u-remember"); got != "fresh" {
		t.Fatalf("token = %q, want the one that expires last", got)
	}
	rememberUserAccessToken("anonymous", "x", time.Now().Add(time.Hour))
	if _, ok := gatewayAccessCache.Load("anonymous"); ok {
		t.Fatal("anonymous callers must never be remembered")
	}
	gatewayAccessCache.Delete("u-remember")
}

func TestRememberUserAccessToken_TokensWithoutExpiryStillCount(t *testing.T) {
	gatewayAccessCache.Delete("u-noexp")
	d := &Daemon{}
	rememberUserAccessToken("u-noexp", "no-exp", time.Time{})
	if got, _ := d.accessTokenForUser(context.Background(), "u-noexp"); got != "no-exp" {
		t.Fatalf("token = %q, a verified token without exp must be usable in the background", got)
	}
	gatewayAccessCache.Delete("u-noexp")
}

func TestBackgroundKey_RunsTasksAsTheOwnerWithoutABrowser(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		user := map[string]string{"dk_owner": "owner-1", "dk_other": "someone-else"}[body["api_key"]]
		if user == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(apiKeyExchangeResponse{AccessToken: "gw-" + user, ExpiresIn: 3600, UserID: user})
	}))
	defer ts.Close()
	d := &Daemon{cfg: &config.Config{Auth: config.Auth{ServiceURL: ts.URL}}}
	gatewayAccessCache.Delete("owner-1")
	d.ensureSecretStore().set("owner-1", bgAuthApp, bgAuthAPIKeyName, "dk_owner")
	if got, _ := d.accessTokenForUser(context.Background(), "owner-1"); got != "gw-owner-1" {
		t.Fatalf("token = %q, the owner's own background key must keep the orchestrator running", got)
	}
	gatewayAccessCache.Delete("owner-2")
	d.ensureSecretStore().set("owner-2", bgAuthApp, bgAuthAPIKeyName, "dk_other")
	if got, _ := d.accessTokenForUser(context.Background(), "owner-2"); got != "" {
		t.Fatalf("a key that resolves to another user must never be used: %q", got)
	}
}
