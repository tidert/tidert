package server

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

type signInHarness struct {
	*deskHarness
	logs *bytes.Buffer
	pk   string
}

func newSignInHarness(t *testing.T, settings string) *signInHarness {
	t.Helper()
	t.Setenv("FLUXRT_AUTH_URL", "")
	t.Setenv("FLUXRT_DEV_LOG_SIGNIN_CODES", "1")
	x := newDeskHarness(t)
	if err := x.d.gdb.AutoMigrate(&models.PublicSignInCode{}, &models.PublicEndUserSession{}); err != nil {
		t.Fatal(err)
	}
	logs := &bytes.Buffer{}
	x.d.logger = slog.New(slog.NewTextHandler(logs, nil))
	_, _, pk := x.project(t, `{"enabled":true,"origins":["https://app.example"],"settings":`+settings+`}`)
	signInLimits = &signInLimiter{counts: map[string]int{}}
	return &signInHarness{deskHarness: x, logs: logs, pk: pk}
}

func (x *signInHarness) post(t *testing.T, path, body string) (int, map[string]any) {
	t.Helper()
	code, raw := x.call(t, "POST", path, map[string]string{"X-Runtime-Key": x.pk, "Origin": "https://app.example"}, body)
	out := map[string]any{}
	_ = json.Unmarshal([]byte(raw), &out)
	return code, out
}

var loggedCode = regexp.MustCompile(`code=(\d{6})`)

func (x *signInHarness) lastCode(t *testing.T) string {
	t.Helper()
	m := loggedCode.FindAllStringSubmatch(x.logs.String(), -1)
	if len(m) == 0 {
		t.Fatal("no code was sent")
	}
	return m[len(m)-1][1]
}

func TestSignIn_ByEmailCodeStaysSignedInAndSignsOut(t *testing.T) {
	x := newSignInHarness(t, `{"sign_in":["email"]}`)
	if code, out := x.post(t, "/api/public/projects/auth/email/start", `{"email":"Awa@App.Example"}`); code != 200 || out["sent"] != true {
		t.Fatalf("start: %d %v", code, out)
	}
	if code, _ := x.post(t, "/api/public/projects/auth/email/start", `{"email":"awa@app.example"}`); code != http.StatusTooManyRequests {
		t.Fatalf("a second code within 30 s must wait: %d", code)
	}
	if code, _ := x.post(t, "/api/public/projects/auth/email/verify", `{"email":"awa@app.example","code":"000000x"}`); code != http.StatusUnauthorized {
		t.Fatalf("wrong code: %d", code)
	}
	code, out := x.post(t, "/api/public/projects/auth/email/verify", `{"email":"awa@app.example","code":"`+x.lastCode(t)+`"}`)
	if code != 200 || !strings.HasPrefix(out["token"].(string), "eut_") || !strings.HasPrefix(out["refresh_token"].(string), "eur_") {
		t.Fatalf("verify: %d %v", code, out)
	}
	user := out["user"].(map[string]any)
	if user["email"] != "awa@app.example" || user["provider"] != "email" || !strings.HasPrefix(user["id"].(string), "eu_") {
		t.Fatalf("user: %v", user)
	}
	if c, _ := x.post(t, "/api/public/projects/auth/email/verify", `{"email":"awa@app.example","code":"`+x.lastCode(t)+`"}`); c != http.StatusUnauthorized {
		t.Fatalf("a code works once: %d", c)
	}

	first := out["refresh_token"].(string)
	code, again := x.post(t, "/api/public/projects/auth/refresh", `{"refresh_token":"`+first+`"}`)
	if code != 200 || again["user"].(map[string]any)["id"] != user["id"] {
		t.Fatalf("refresh: %d %v", code, again)
	}
	second := again["refresh_token"].(string)
	if second == first {
		t.Fatal("the refresh token must rotate")
	}
	if c, _ := x.post(t, "/api/public/projects/auth/refresh", `{"refresh_token":"`+first+`"}`); c != http.StatusUnauthorized {
		t.Fatalf("an old refresh token is refused: %d", c)
	}
	if c, _ := x.post(t, "/api/public/projects/auth/refresh", `{"refresh_token":"`+second+`"}`); c != http.StatusUnauthorized {
		t.Fatalf("replaying an old token signs the account out everywhere: %d", c)
	}

	_, out = x.post(t, "/api/public/projects/auth/email/start", `{"email":"bob@app.example"}`)
	_, out = x.post(t, "/api/public/projects/auth/email/verify", `{"email":"bob@app.example","code":"`+x.lastCode(t)+`"}`)
	rt := out["refresh_token"].(string)
	x.post(t, "/api/public/projects/auth/signout", `{"refresh_token":"`+rt+`"}`)
	if c, _ := x.post(t, "/api/public/projects/auth/refresh", `{"refresh_token":"`+rt+`"}`); c != http.StatusUnauthorized {
		t.Fatalf("signed out: %d", c)
	}
}

func TestSignIn_FiveWrongCodesBurnIt(t *testing.T) {
	x := newSignInHarness(t, `{"sign_in":["email"]}`)
	x.post(t, "/api/public/projects/auth/email/start", `{"email":"a@app.example"}`)
	good := x.lastCode(t)
	for i := 0; i < 5; i++ {
		x.post(t, "/api/public/projects/auth/email/verify", `{"email":"a@app.example","code":"999999"}`)
	}
	if good == "999999" {
		t.Skip("unlucky draw")
	}
	if c, _ := x.post(t, "/api/public/projects/auth/email/verify", `{"email":"a@app.example","code":"`+good+`"}`); c != http.StatusUnauthorized {
		t.Fatalf("after five wrong tries the code is dead: %d", c)
	}
}

func TestSignIn_OnlyTheMethodsTheAppTurnedOnAndItsOwnSites(t *testing.T) {
	x := newSignInHarness(t, `{"guests":true}`)
	if c, _ := x.post(t, "/api/public/projects/auth/email/start", `{"email":"a@app.example"}`); c != http.StatusForbidden {
		t.Fatalf("e-mail sign-in is off: %d", c)
	}
	code, raw := x.call(t, "POST", "/api/public/projects/auth/email/start", map[string]string{"X-Runtime-Key": x.pk, "Origin": "https://evil.example"}, `{"email":"a@app.example"}`)
	if code != http.StatusForbidden {
		t.Fatalf("another site: %d %s", code, raw)
	}
	code, raw = x.call(t, "GET", "/api/public/projects/auth/config", map[string]string{"X-Runtime-Key": x.pk}, "")
	if code != 200 || !strings.Contains(raw, `"methods":[]`) || !strings.Contains(raw, `"guests":true`) {
		t.Fatalf("config: %d %s", code, raw)
	}
}

func TestSignIn_GoogleOnlyRedirectsBackToTheAppsOwnSites(t *testing.T) {
	t.Setenv("FLUXRT_APP_GOOGLE_CLIENT_ID", "cid")
	t.Setenv("FLUXRT_APP_GOOGLE_CLIENT_SECRET", "sec")
	t.Setenv("FLUXRT_PUBLIC_API_URL", "https://api.test")
	x := newSignInHarness(t, `{"sign_in":["google"]}`)
	start := func(redirect string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/api/public/projects/auth/google/start?key="+x.pk+"&redirect="+url.QueryEscape(redirect), nil)
		rec := httptest.NewRecorder()
		x.h.ServeHTTP(rec, req)
		return rec
	}
	for _, bad := range []string{"https://evil.example/", "https://app.example.evil.example/", "javascript:alert(1)", "https://user@app.example/"} {
		if rec := start(bad); rec.Code != http.StatusBadRequest {
			t.Errorf("%s must be refused: %d", bad, rec.Code)
		}
	}
	rec := start("https://app.example/account?x=1")
	if rec.Code != http.StatusFound {
		t.Fatalf("start: %d %s", rec.Code, rec.Body)
	}
	loc, _ := url.Parse(rec.Header().Get("Location"))
	q := loc.Query()
	if loc.Host != "accounts.google.com" || q.Get("redirect_uri") != "https://api.test/api/public/projects/auth/google/callback" || q.Get("code_challenge") == "" {
		t.Fatalf("google url: %s", loc)
	}
	// A callback without the browser's cookie (someone else's link) is refused.
	req := httptest.NewRequest("GET", "/api/public/projects/auth/google/callback?code=c&state="+url.QueryEscape(q.Get("state")), nil)
	rec2 := httptest.NewRecorder()
	x.h.ServeHTTP(rec2, req)
	if rec2.Code != http.StatusBadRequest {
		t.Fatalf("callback without cookie: %d", rec2.Code)
	}
	// A forged state is refused even with a cookie.
	req = httptest.NewRequest("GET", "/api/public/projects/auth/google/callback?code=c&state=e30.AAAA", nil)
	req.AddCookie(&http.Cookie{Name: googleStateCookie, Value: "x"})
	rec3 := httptest.NewRecorder()
	x.h.ServeHTTP(rec3, req)
	if rec3.Code != http.StatusBadRequest {
		t.Fatalf("forged state: %d", rec3.Code)
	}
}

func TestSignIn_ClientAddressCannotBeForged(t *testing.T) {
	req := func(remote string, h map[string]string) *http.Request {
		r := httptest.NewRequest("POST", "/", nil)
		r.RemoteAddr = remote
		for k, v := range h {
			r.Header.Set(k, v)
		}
		return r
	}
	// The HTTP adapter resolves RemoteAddr from the hops it trusts
	// (adapters/transport/http/realip.go); here every header is the caller's own.
	cases := []struct {
		r    *http.Request
		want string
	}{
		{req("203.0.113.9:5000", map[string]string{"X-Forwarded-For": "1.2.3.4"}), "203.0.113.9"},
		{req("203.0.113.9:5000", map[string]string{"CF-Connecting-IP": "192.0.2.5", "X-Real-IP": "1.2.3.4"}), "203.0.113.9"},
		{req("198.51.100.7", nil), "198.51.100.7"},
		{req("127.0.0.1:5000", nil), "127.0.0.1"},
	}
	for i, c := range cases {
		if got := signInClientIP(c.r); got != c.want {
			t.Errorf("case %d: %q, want %q", i, got, c.want)
		}
	}
}
