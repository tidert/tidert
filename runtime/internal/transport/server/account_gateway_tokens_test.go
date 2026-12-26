package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/publicapi"
	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

func fakeAccountJWT(sub string, exp time.Time) string {
	head := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"ES256","typ":"JWT"}`))
	body, _ := json.Marshal(map[string]any{"sub": sub, "exp": exp.Unix()})
	return head + "." + base64.RawURLEncoding.EncodeToString(body) + ".sig"
}

func accountAuthServer(t *testing.T, path string, tokens ...string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != path || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		var body struct {
			RefreshToken string `json:"refresh_token"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.RefreshToken == "" {
			http.Error(w, "missing", http.StatusBadRequest)
			return
		}
		n := int(calls.Add(1)) - 1
		if n >= len(tokens) {
			n = len(tokens) - 1
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  tokens[n],
			"refresh_token": fmt.Sprintf("rt-rotated-%d", n),
			"expires_in":    int(time.Until(expOf(tokens[n])).Seconds()),
		})
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func expOf(tok string) time.Time {
	exp, _ := unverifiedExpSub(tok)
	return exp
}

func clearAccountState() {
	clearGatewayAccessCache()
	gatewaySubOwner.Range(func(k, _ any) bool {
		gatewaySubOwner.Delete(k)
		return true
	})
}

func postMessageAs(t *testing.T, h *apiHarness, runner *fakeRunner, sessionID, userID, bearer string) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/apps/app-1/sessions",
		strings.NewReader(`{"session_id":"`+sessionID+`","message":"hi"}`))
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(withUserID(req.Context(), userID))
	rec := httptest.NewRecorder()
	h.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	runner.waitCalled(t, 3*time.Second)
	in, _ := runner.snapshot()
	return in.UserJWT
}

func TestAccountGatewayTokens_PlainRequestUsesTheUsersAccountToken(t *testing.T) {
	clearAccountState()
	account := fakeAccountJWT("usr_1", time.Now().Add(15*time.Minute))
	auth, calls := accountAuthServer(t, "/auth/v1/refresh", account)

	h := newAPIHarness(t)
	h.daemon.cfg.Auth.RefreshURL = auth.URL + "/auth/v1/refresh"
	h.daemon.cfg.Auth.AccountGatewayTokens = true
	runner := newFakeRunner()
	h.daemon.engine = runner
	h.daemon.ensureSecretStore().set("acct_usr_1", bgAuthApp, bgAuthKey, "rt-1")

	got := postMessageAs(t, h, runner, "acct-1", "acct_usr_1", "daemon-user-token")
	if got != account {
		t.Fatalf("UserJWT=%q want the account token", got)
	}
	if calls.Load() != 1 {
		t.Fatalf("refresh calls=%d want 1 at the configured refresh_url", calls.Load())
	}
	if v, _ := h.daemon.ensureSecretStore().get("acct_usr_1", bgAuthApp, bgAuthKey); v != "rt-rotated-0" {
		t.Fatalf("rotated refresh token not kept: %q", v)
	}
}

func TestAccountGatewayTokens_OffKeepsTheRequestBearer(t *testing.T) {
	clearAccountState()
	auth, calls := accountAuthServer(t, "/auth/v1/refresh", fakeAccountJWT("usr_1", time.Now().Add(15*time.Minute)))

	h := newAPIHarness(t)
	h.daemon.cfg.Auth.RefreshURL = auth.URL + "/auth/v1/refresh"
	runner := newFakeRunner()
	h.daemon.engine = runner
	h.daemon.ensureSecretStore().set("acct_usr_1", bgAuthApp, bgAuthKey, "rt-1")

	if got := postMessageAs(t, h, runner, "acct-2", "acct_usr_1", "daemon-user-token"); got != "daemon-user-token" {
		t.Fatalf("UserJWT=%q want the request bearer when the setting is off", got)
	}
	if calls.Load() != 0 {
		t.Fatalf("refresh called %d times with the setting off", calls.Load())
	}
}

func TestAccountGatewayTokens_UserWithoutStoredSessionKeepsTheBearer(t *testing.T) {
	clearAccountState()
	auth, calls := accountAuthServer(t, "/auth/v1/refresh", fakeAccountJWT("usr_1", time.Now().Add(15*time.Minute)))

	h := newAPIHarness(t)
	h.daemon.cfg.Auth.RefreshURL = auth.URL + "/auth/v1/refresh"
	h.daemon.cfg.Auth.AccountGatewayTokens = true
	runner := newFakeRunner()
	h.daemon.engine = runner

	if got := postMessageAs(t, h, runner, "acct-3", "someone_else", "their-bearer"); got != "their-bearer" {
		t.Fatalf("UserJWT=%q want the bearer for a user who stored no session", got)
	}
	if calls.Load() != 0 {
		t.Fatalf("refresh called %d times for a user without a stored session", calls.Load())
	}
}

func TestAccountGatewayTokens_RenewalFindsTheDaemonUserBehindTheProviderSubject(t *testing.T) {
	clearAccountState()
	soon := fakeAccountJWT("usr_1", time.Now().Add(30*time.Second))
	later := fakeAccountJWT("usr_1", time.Now().Add(15*time.Minute))
	auth, calls := accountAuthServer(t, "/auth/v1/refresh", soon, later)

	h := newAPIHarness(t)
	h.daemon.cfg.Auth.RefreshURL = auth.URL + "/auth/v1/refresh"
	h.daemon.cfg.Auth.AccountGatewayTokens = true
	h.daemon.ensureSecretStore().set("acct_usr_1", bgAuthApp, bgAuthKey, "rt-1")

	first, err := h.daemon.accessTokenForUser(context.Background(), "acct_usr_1")
	if err != nil || first != soon {
		t.Fatalf("first token=%q err=%v", first, err)
	}
	if fresh := h.daemon.freshGatewayJWT(first); fresh != later {
		t.Fatalf("renewal of a token about to expire gave %q, want the next account token", fresh)
	}
	if calls.Load() != 2 {
		t.Fatalf("refresh calls=%d want 2", calls.Load())
	}
}

func TestV1_AccountSessionIsKeptForTheEndUserAndForgottenOnSignOut(t *testing.T) {
	clearAccountState()
	account := fakeAccountJWT("usr_9", time.Now().Add(15*time.Minute))
	auth, _ := accountAuthServer(t, "/auth/v1/refresh", account)

	x := newV1Harness(t)
	x.d.cfg.Auth.RefreshURL = auth.URL + "/auth/v1/refresh"
	x.d.cfg.Auth.AccountGatewayTokens = true
	projID, sk, _ := x.project(t, `{"enabled":true}`)
	serverAuth := map[string]string{"Authorization": "Bearer " + sk}
	rec, minted := x.do(t, "POST", "/v1/users/acct_usr_9/token", serverAuth, `{}`)
	userTok, _ := minted["token"].(string)
	if rec.Code != http.StatusCreated || userTok == "" {
		t.Fatalf("mint: %d %v", rec.Code, minted)
	}

	if rec, out := x.do(t, "PUT", "/v1/users/acct_usr_9/account-session", map[string]string{"Authorization": "Bearer " + userTok}, `{"refresh_token":"rt-9"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("an end-user token stored a session: %d %v", rec.Code, out)
	}
	if rec, out := x.do(t, "PUT", "/v1/users/acct_usr_9/account-session", serverAuth, `{}`); rec.Code != http.StatusUnprocessableEntity && rec.Code != http.StatusBadRequest {
		t.Fatalf("an empty refresh token was accepted: %d %v", rec.Code, out)
	}
	if rec, out := x.do(t, "PUT", "/v1/users/acct_usr_9/account-session", serverAuth, `{"refresh_token":"rt-9"}`); rec.Code != http.StatusOK || out["account_session"] != true {
		t.Fatalf("put account session: %d %v", rec.Code, out)
	}

	u, err := publicapi.New(x.d.gdb).FindEndUser(context.Background(), projID, "acct_usr_9")
	if err != nil {
		t.Fatal(err)
	}
	uid := publicapi.EndUserPrincipal(u)
	got, err := x.d.accessTokenForUser(context.Background(), uid)
	if err != nil || got != account {
		t.Fatalf("account token for the end user: %q err=%v", got, err)
	}

	if rec, out := x.do(t, "POST", "/v1/users/acct_usr_9/sign-out", serverAuth, ""); rec.Code != http.StatusOK {
		t.Fatalf("sign-out: %d %v", rec.Code, out)
	}
	if _, ok := x.d.ensureSecretStore().get(uid, bgAuthApp, bgAuthKey); ok {
		t.Fatal("the account session survived the sign-out")
	}
	if tok := cachedAccessToken(uid); tok != "" {
		t.Fatal("the account token stayed cached after sign-out")
	}
}

func TestV1_AccountSessionWithAGatewayKeySendsThatKeyAndReplacesTheAccount(t *testing.T) {
	clearAccountState()
	account := fakeAccountJWT("usr_7", time.Now().Add(15*time.Minute))
	auth, _ := accountAuthServer(t, "/auth/v1/refresh", account)

	x := newV1Harness(t)
	x.d.cfg.Auth.RefreshURL = auth.URL + "/auth/v1/refresh"
	x.d.cfg.Auth.AccountGatewayTokens = true
	projID, sk, _ := x.project(t, `{"enabled":true}`)
	serverAuth := map[string]string{"Authorization": "Bearer " + sk}
	if rec, out := x.do(t, "POST", "/v1/users/usr_7/token", serverAuth, `{}`); rec.Code != http.StatusCreated {
		t.Fatalf("mint: %d %v", rec.Code, out)
	}
	u, err := publicapi.New(x.d.gdb).FindEndUser(context.Background(), projID, "usr_7")
	if err != nil {
		t.Fatal(err)
	}
	uid := publicapi.EndUserPrincipal(u)
	put := func(body string, want int) {
		t.Helper()
		if rec, out := x.do(t, "PUT", "/v1/users/usr_7/account-session", serverAuth, body); rec.Code != want {
			t.Fatalf("put %s: %d %v", body, rec.Code, out)
		}
	}
	sent := func(want string) {
		t.Helper()
		if got, err := x.d.accessTokenForUser(context.Background(), uid); err != nil || got != want {
			t.Fatalf("sent %q, want %q (err=%v)", got, want, err)
		}
	}

	put(`{"refresh_token":"rt-7"}`, http.StatusOK)
	sent(account)
	put(`{"refresh_token":"rt-7","api_key":"sk-own"}`, http.StatusUnprocessableEntity)
	put(`{"api_key":"sk-own"}`, http.StatusOK)
	sent("sk-own")
	if _, ok := x.d.ensureSecretStore().get(uid, bgAuthApp, bgAuthKey); ok {
		t.Fatal("the account's refresh token stayed behind the key")
	}
	if rec, out := x.do(t, "DELETE", "/v1/users/usr_7/account-session", serverAuth, ""); rec.Code != http.StatusOK || out["account_session"] != false {
		t.Fatalf("delete account session: %d %v", rec.Code, out)
	}
	sent("")
	put(`{"refresh_token":"rt-7"}`, http.StatusOK)
	sent(account)
	put(`{"api_key":"sk-own"}`, http.StatusOK)
	if rec, out := x.do(t, "POST", "/v1/users/usr_7/sign-out", serverAuth, ""); rec.Code != http.StatusOK {
		t.Fatalf("sign-out: %d %v", rec.Code, out)
	}
	sent("")
}

func TestAccountGatewayTokens_AV1RequestUsesTheAccountOfItsEndUser(t *testing.T) {
	clearAccountState()
	x := newV1Harness(t)
	x.d.cfg.Auth.AccountGatewayTokens = true
	x.d.ensureSecretStore().set(embedUserPrefix+"u1", bgAuthApp, bgAuthGatewayKey, "sk-own")
	for _, uid := range []string{"", "anonymous"} {
		req := httptest.NewRequest(http.MethodGet, "/v1/conversations/c1", nil)
		req.Header.Set("Authorization", "Bearer eut_local")
		ctx := context.WithValue(withUserID(req.Context(), uid), v1PrincipalKey, &v1Principal{Kind: v1Project, User: &models.PublicEndUser{ID: "u1"}})
		if got := x.d.resolveGatewayJWT(req.WithContext(ctx)); got != "sk-own" {
			t.Fatalf("caller %q: the gateway got %q, not the end user's own credential", uid, got)
		}
	}
}
