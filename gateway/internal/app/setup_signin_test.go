package app

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/tidert/tidert/gateway/internal/config"
)

func TestSetup_FirstAccountThenPasswordSignIn(t *testing.T) {
	key := strings.Repeat("k", 48)
	g := newGateway(t, func(c *config.Config) { c.AuthDisabled = false; c.AdminKey = key })
	admin := bearer(key)

	code, out := g.do("GET", "/setup/status", nil)
	if code != 200 || !strings.Contains(string(out), `"finished":false`) || !strings.Contains(string(out), `"password_sign_in":false`) {
		t.Fatalf("status before setup: %d %s", code, out)
	}
	body := map[string]any{"username": "Paul", "password": "a long enough password"}
	if code, out := g.do("POST", "/admin/setup/account", body); code != 401 {
		t.Fatalf("an anonymous visitor created the account: %d %s", code, out)
	}
	if code, out := g.do("POST", "/admin/setup/account", map[string]any{"username": "paul", "password": "short"}, admin...); code != 422 {
		t.Fatalf("short password: %d %s", code, out)
	}
	if code, out := g.do("POST", "/admin/setup/account", body, admin...); code != 201 {
		t.Fatalf("create: %d %s", code, out)
	}
	if code, out := g.do("POST", "/admin/setup/account", map[string]any{"username": "intruder", "password": "another long password"}, admin...); code != 409 {
		t.Fatalf("a second account through setup: %d %s", code, out)
	}

	if code, out := g.do("POST", "/auth/password/login", map[string]any{"username": "paul", "password": "a long enough passworD"}); code != 401 {
		t.Fatalf("wrong password: %d %s", code, out)
	}
	code, out = g.do("POST", "/auth/password/login", map[string]any{"username": "PAUL", "password": "a long enough password"})
	if code != 200 {
		t.Fatalf("login: %d %s", code, out)
	}
	var session struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(out, &session)
	if !strings.HasPrefix(session.Token, "tide-session-") {
		t.Fatalf("token: %s", out)
	}
	if code, out := g.do("GET", "/admin/setup", nil, bearer(session.Token)...); code != 200 || !strings.Contains(string(out), `"has_account":true`) {
		t.Fatalf("admin with the password session: %d %s", code, out)
	}
	if code, out := g.do("POST", "/admin/setup/finish", map[string]any{"skipped": false}, bearer(session.Token)...); code != 200 {
		t.Fatalf("finish: %d %s", code, out)
	}
	if code, out := g.do("GET", "/setup/status", nil); code != 200 || !strings.Contains(string(out), `"finished":true`) || !strings.Contains(string(out), `"password_sign_in":true`) {
		t.Fatalf("status after setup: %d %s", code, out)
	}
	if code, out := g.do("POST", "/auth/password/logout", nil, bearer(session.Token)...); code != 204 {
		t.Fatalf("logout: %d %s", code, out)
	}
	if code, _ := g.do("GET", "/admin/setup", nil, bearer(session.Token)...); code != 401 {
		t.Fatalf("the session still works after logout: %d", code)
	}
}

func TestPasswordSignIn_LocksANameAfterFiveFailures(t *testing.T) {
	key := strings.Repeat("k", 48)
	g := newGateway(t, func(c *config.Config) { c.AuthDisabled = false; c.AdminKey = key })
	if code, out := g.do("POST", "/admin/setup/account", map[string]any{"username": "admin", "password": "a long enough password"}, bearer(key)...); code != 201 {
		t.Fatalf("%d %s", code, out)
	}
	for i := 0; i < 5; i++ {
		if code, _ := g.do("POST", "/auth/password/login", map[string]any{"username": "admin", "password": "wrong password 123"}); code != 401 {
			t.Fatalf("try %d: %d", i, code)
		}
	}
	code, out := g.do("POST", "/auth/password/login", map[string]any{"username": "admin", "password": "a long enough password"})
	if code != 429 {
		t.Fatalf("the sixth try, right password: %d %s", code, out)
	}
	if strings.Contains(string(out), "tide-session-") {
		t.Fatal("a session was given while locked")
	}
}
