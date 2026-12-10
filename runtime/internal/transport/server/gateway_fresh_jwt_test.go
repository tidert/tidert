package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func fakeJWT(sub string, exp time.Time) string {
	claims := map[string]any{"sub": sub}
	if !exp.IsZero() {
		claims["exp"] = exp.Unix()
	}
	raw, _ := json.Marshal(claims)
	return "h." + base64.RawURLEncoding.EncodeToString(raw) + ".s"
}

func TestFreshGatewayJWT_ALongRunNeverCallsTheModelWithAnExpiredToken(t *testing.T) {
	h := sarahHarness(t)
	d := h.daemon
	var refreshes atomic.Int32
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/auth/refresh" {
			w.WriteHeader(404)
			return
		}
		_, _ = io.ReadAll(r.Body)
		n := refreshes.Add(1)
		time.Sleep(30 * time.Millisecond)
		_, _ = fmt.Fprintf(w, `{"access_token":%q,"refresh_token":"rt-%d","expires_in":900}`, fakeJWT("awa", time.Now().Add(15*time.Minute)), n)
	}))
	defer auth.Close()
	d.cfg.Auth.ServiceURL = auth.URL
	gatewayAccessCache.Delete("awa")
	t.Cleanup(func() { gatewayAccessCache.Delete("awa") })
	d.ensureSecretStore().set("awa", bgAuthApp, bgAuthKey, "rt-0")

	valid := fakeJWT("awa", time.Now().Add(10*time.Minute))
	if d.freshGatewayJWT(valid) != valid {
		t.Fatal("a token still valid is used as is")
	}
	forever := fakeJWT("awa", time.Time{})
	if d.freshGatewayJWT(forever) != forever {
		t.Fatal("a token without expiry is left alone")
	}
	if refreshes.Load() != 0 {
		t.Fatal("nothing is renewed while tokens are valid")
	}

	expiring := fakeJWT("awa", time.Now().Add(20*time.Second))
	var wg sync.WaitGroup
	got := make([]string, 20)
	for i := range got {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			got[i] = d.freshGatewayJWT(expiring)
		}(i)
	}
	wg.Wait()
	for _, tok := range got {
		exp, sub := unverifiedExpSub(tok)
		if sub != "awa" || time.Until(exp) < 10*time.Minute {
			t.Fatalf("a call made with an expiring token goes out with a fresh one: %q", tok)
		}
	}
	if n := refreshes.Load(); n != 1 {
		t.Fatalf("twenty calls at once renew once, so a rotated refresh token is never presented twice: %d", n)
	}
	if rt, _ := d.ensureSecretStore().get("awa", bgAuthApp, bgAuthKey); rt != "rt-1" {
		t.Fatalf("the rotated refresh token is kept: %q", rt)
	}
	if _, err := d.accessTokenForUser(context.Background(), "awa"); err != nil || refreshes.Load() != 1 {
		t.Fatal("the fresh token is reused from the cache")
	}
}

func TestAccessTokenForUser_ARefusedRefreshTokenIsDroppedNotRetriedForever(t *testing.T) {
	h := sarahHarness(t)
	d := h.daemon
	var calls atomic.Int32
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer auth.Close()
	d.cfg.Auth.ServiceURL = auth.URL
	gatewayAccessCache.Delete("koffi")
	d.ensureSecretStore().set("koffi", bgAuthApp, bgAuthKey, "rt-dead")
	for i := 0; i < 5; i++ {
		_, _ = d.accessTokenForUser(context.Background(), "koffi")
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("a refused refresh token is presented once, then dropped: %d calls", n)
	}
	if _, ok := d.ensureSecretStore().get("koffi", bgAuthApp, bgAuthKey); ok {
		t.Fatal("the dead refresh token is no longer stored")
	}
}
