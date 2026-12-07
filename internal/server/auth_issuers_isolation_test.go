package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// A host user's id ends up in paths and composed keys: it stays a plain name.
func TestTrustedIssuers_RefusesAUserOrTenantThatIsNotAPlainName(t *testing.T) {
	v, _, _, host := twoIssuerVerifier(t)
	for _, bad := range []string{"../../etc", "a/b", `a\b`, "a:b", "..", "a b", "a\nb", "é"} {
		user := hostUserClaims(host)
		user["sub"] = bad
		if _, err := v.Verify(context.Background(), host.sign(t, user)); err == nil {
			t.Errorf("user %q accepted", bad)
		}
		tenant := hostUserClaims(host)
		tenant["app_metadata"] = map[string]any{"org_id": bad}
		if _, err := v.Verify(context.Background(), host.sign(t, tenant)); err == nil {
			t.Errorf("tenant %q accepted", bad)
		}
	}
	for _, good := range []string{"auth0|5f7c", "anna@example.com", "4f1c0d2e-0000-4000-8000-000000000001", "a.b_c"} {
		user := hostUserClaims(host)
		user["sub"] = good
		if c, err := v.Verify(context.Background(), host.sign(t, user)); err != nil || c.UserID != "myapp:"+good {
			t.Errorf("user %q: %v", good, err)
		}
	}
}

// What a handler would forward to the model gateway is the daemon's own token
// or nothing: a host application's token never leaves the daemon.
func TestTrustedIssuers_AHostTokenIsNeverForwarded(t *testing.T) {
	v, own, ownServer, host := twoIssuerVerifier(t)
	d := &Daemon{}
	var forwarded, user string
	h := jwtAuthMiddleware(v, false, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwarded, user = d.resolveGatewayJWT(r), userIDOf(r.Context())
	}))
	send := func(token string) *http.Request {
		req := httptest.NewRequest(http.MethodGet, "/api/x", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		h.ServeHTTP(httptest.NewRecorder(), req)
		return req
	}

	send(host.sign(t, hostUserClaims(host)))
	if user != "myapp:4f1c0d2e-0000-4000-8000-000000000001" || forwarded != "" {
		t.Fatalf("a host token is verified, then dropped: user=%q forwarded=%v", user, forwarded != "")
	}
	if cachedAccessToken(user) != "" {
		t.Fatal("a host token is kept for later forwarding")
	}

	ownToken := own.sign(t, jwt.MapClaims{"iss": ownServer.URL(), "sub": "alice", "exp": time.Now().Add(time.Hour).Unix()})
	send(ownToken)
	if user != "alice" || forwarded != ownToken {
		t.Fatalf("the daemon's own token is forwarded as before: user=%q", user)
	}
}

// "x" does not own the connection of the host user "myapp:x".
func TestOwnsConnection_NeedsTheWholeUserID(t *testing.T) {
	cases := []struct {
		provider, user string
		want           bool
	}{
		{derivedConnectionProvider("telegram", "alice"), "alice", true},
		{derivedConnectionProvider("telegram", "myapp:alice"), "myapp:alice", true},
		{derivedConnectionProvider("telegram", "myapp:alice"), "alice", false},
		{derivedConnectionProvider("telegram", "alice"), "myapp:alice", false},
		{"telegram", "telegram", false},
	}
	for _, c := range cases {
		if got := ownsConnection(c.provider, c.user); got != c.want {
			t.Errorf("ownsConnection(%q, %q) = %v, want %v", c.provider, c.user, got, c.want)
		}
	}
}
