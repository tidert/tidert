package app

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/tidert/tidert/gateway/internal/config"
)

func TestDirectory_TheDashboardSeesWhoUsedTheGateway(t *testing.T) {
	id := newIssuer(t)
	up := newUpstream(t)
	g := newGateway(t, func(c *config.Config) { id.trust(c) })
	g.adminAuth = bearer(id.token(t, "admin-1", "roles", []string{"admin"}))
	g.route(up, "m1", "up-model")
	up.reply = jsonReply("ok")
	for _, u := range []struct{ sub, email, name string }{{"u-ada", "ada@acme.test", "Ada Lovelace"}, {"u-bob", "bob@acme.test", ""}} {
		if code, _ := g.do("POST", "/v1/chat/completions", chatOf("hi"), bearer(id.token(t, u.sub, "email", u.email, "name", u.name))...); code != 200 {
			t.Fatal("request")
		}
	}
	type user struct {
		UserID string  `json:"user_id"`
		Email  *string `json:"email"`
		Name   *string `json:"name"`
	}
	var list struct {
		Users []user `json:"users"`
		Total int    `json:"total"`
	}
	deadline := time.Now().Add(12 * time.Second)
	for {
		_, out := g.do("GET", "/admin/users?q=acme", nil, g.adminAuth...)
		_ = json.Unmarshal(out, &list)
		if list.Total == 2 || time.Now().After(deadline) {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if list.Total != 2 {
		t.Fatalf("the directory lists %d users, want 2: %+v", list.Total, list.Users)
	}
	code, out := g.do("GET", "/admin/users/u-ada", nil, g.adminAuth...)
	var ada user
	_ = json.Unmarshal(out, &ada)
	if code != 200 || ada.Email == nil || *ada.Email != "ada@acme.test" || ada.Name == nil || *ada.Name != "Ada Lovelace" {
		t.Fatalf("one user: %d %s", code, out)
	}
	if code, _ := g.do("GET", "/admin/users", nil, bearer(id.token(t, "u-bob"))...); code != 403 {
		t.Fatalf("a user does not read the directory: %d", code)
	}
}
