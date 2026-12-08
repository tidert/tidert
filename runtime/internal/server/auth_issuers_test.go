package server

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/platform/config"
)

// A host application's identity provider, Supabase-style: ES256 keys, issuer
// ".../auth/v1", audience "authenticated", the organization in app_metadata.
type ecIssuer struct {
	priv   *ecdsa.PrivateKey
	kid    string
	server *httptest.Server
}

func newECIssuer(t *testing.T, kid string) *ecIssuer {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	is := &ecIssuer{priv: priv, kid: kid}
	mux := http.NewServeMux()
	mux.HandleFunc("/auth/v1/.well-known/jwks.json", func(w http.ResponseWriter, r *http.Request) {
		pub := priv.PublicKey
		coord := func(b []byte) string {
			padded := make([]byte, 32)
			copy(padded[32-len(b):], b)
			return base64.RawURLEncoding.EncodeToString(padded)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]any{{
			"kty": "EC", "crv": "P-256", "kid": kid, "alg": "ES256", "use": "sig",
			"x": coord(pub.X.Bytes()), "y": coord(pub.Y.Bytes()),
		}}})
	})
	is.server = httptest.NewServer(mux)
	t.Cleanup(is.server.Close)
	return is
}

func (is *ecIssuer) issuer() string { return is.server.URL + "/auth/v1" }

func (is *ecIssuer) jwks(t *testing.T) *JWKS {
	t.Helper()
	j := NewJWKS(JWKSConfig{Issuer: is.issuer(), JWKSURL: is.issuer() + "/.well-known/jwks.json", RefreshInterval: time.Hour})
	if err := j.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = j.Stop(context.Background()) })
	return j
}

func (is *ecIssuer) sign(t *testing.T, claims jwt.MapClaims) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodES256, claims)
	tok.Header["kid"] = is.kid
	s, err := tok.SignedString(is.priv)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func hostUserClaims(is *ecIssuer) jwt.MapClaims {
	return jwt.MapClaims{
		"iss":          is.issuer(),
		"aud":          "authenticated",
		"sub":          "4f1c0d2e-0000-4000-8000-000000000001",
		"role":         "authenticated",
		"exp":          time.Now().Add(time.Hour).Unix(),
		"app_metadata": map[string]any{"org_id": "org_82"},
	}
}

// The daemon's own issuer (RS256) next to a host application's issuer (ES256).
func twoIssuerVerifier(t *testing.T, uses ...string) (*JWTVerifier, *rsaTestKey, *jwksTestServer, *ecIssuer) {
	t.Helper()
	own := newRSAKey(t, "own-1")
	ownServer := newJWKSTestServer(t, own)
	host := newECIssuer(t, "host-1")
	v := NewMultiIssuerVerifier(time.Minute,
		TrustedIssuer{Issuer: ownServer.URL(), JWKS: startJWKS(t, ownServer), TrustClaims: true, ForwardToken: true},
		TrustedIssuer{
			ID: "myapp", Issuer: host.issuer(), Audience: "authenticated", JWKS: host.jwks(t),
			SubjectPrefix: "myapp:", TenantClaim: "app_metadata.org_id", RequireTenant: true, RequireExpiry: true,
			AllowedFor: uses,
		},
	)
	return v, own, ownServer, host
}

func TestTrustedIssuers_AHostUserTokenSignedES256OpensANamespacedSession(t *testing.T) {
	v, _, _, host := twoIssuerVerifier(t)

	c, err := v.Verify(context.Background(), host.sign(t, hostUserClaims(host)))
	if err != nil {
		t.Fatalf("an ES256 token from a trusted host issuer is accepted: %v", err)
	}
	if c.UserID != "myapp:4f1c0d2e-0000-4000-8000-000000000001" {
		t.Fatalf("the user is namespaced by the host application: %q", c.UserID)
	}
	if c.Tenant != "myapp:org_82" || c.Issuer != host.issuer() {
		t.Fatalf("tenant and issuer come from the token: tenant=%q issuer=%q", c.Tenant, c.Issuer)
	}
}

func TestTrustedIssuers_TheDaemonsOwnIssuerKeepsWorkingBesideAHostIssuer(t *testing.T) {
	v, own, ownServer, _ := twoIssuerVerifier(t)

	c, err := v.Verify(context.Background(), own.sign(t, jwt.MapClaims{
		"iss": ownServer.URL(), "sub": "alice", "roles": []string{"admin"}, "exp": time.Now().Add(time.Hour).Unix(),
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.UserID != "alice" || len(c.Roles) != 1 || c.Roles[0] != "admin" {
		t.Fatalf("the daemon's own users are unchanged: %+v", c)
	}
}

func TestTrustedIssuers_AHostIssuerCannotGrantDaemonRoles(t *testing.T) {
	v, _, _, host := twoIssuerVerifier(t)
	claims := hostUserClaims(host)
	claims["roles"] = []string{"admin"}
	claims["permissions"] = []string{"*"}

	c, err := v.Verify(context.Background(), host.sign(t, claims))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Roles) != 0 || len(c.Permissions) != 0 {
		t.Fatalf("roles from an issuer without trust_claims are dropped: roles=%v perms=%v", c.Roles, c.Permissions)
	}
}

func TestTrustedIssuers_AHostIssuerCannotGrantPlansScopesOrDelegation(t *testing.T) {
	v, _, _, host := twoIssuerVerifier(t)
	claims := hostUserClaims(host)
	granted := map[string]any{
		"act": map[string]any{"sub": "agent"}, "agents": []string{"*"}, "apps": []string{"*"},
		"token_use": "embed_user", "owner": "alice", "plan_tier": "enterprise", "features": map[string]any{"plan_tier": "pro"},
		"scope": "*", "module": "admin", "mfa": true, "grant": "all", "project": "p", "attributes": map[string]any{"plan_tier": "pro"},
	}
	for k, val := range granted {
		claims[k] = val
	}
	claims["email"] = "anna@example.com"

	c, err := v.Verify(context.Background(), host.sign(t, claims))
	if err != nil {
		t.Fatal(err)
	}
	for k := range granted {
		if _, kept := c.Raw[k]; kept {
			t.Errorf("claim %q from an issuer without trust_claims reaches the daemon", k)
		}
	}
	if c.Raw["sub"] != c.UserID || c.Raw["email"] != "anna@example.com" || c.Email != "anna@example.com" {
		t.Fatalf("the identity claims are kept, sub namespaced: %v", c.Raw)
	}
}

func TestTrustedIssuers_RefusesWhatNoTrustedIssuerVouchesFor(t *testing.T) {
	v, _, _, host := twoIssuerVerifier(t)
	stranger := newECIssuer(t, "host-1")

	unknown := hostUserClaims(stranger)
	forged := hostUserClaims(host) // the trusted issuer's name, a stranger's key
	wrongAudience := hostUserClaims(host)
	wrongAudience["aud"] = "someone-else"
	noExpiry := hostUserClaims(host)
	delete(noExpiry, "exp")
	noTenant := hostUserClaims(host)
	delete(noTenant, "app_metadata")

	for name, claims := range map[string]jwt.MapClaims{
		"unknown issuer": unknown, "forged signature": forged,
	} {
		if _, err := v.Verify(context.Background(), stranger.sign(t, claims)); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
	for name, claims := range map[string]jwt.MapClaims{
		"wrong audience": wrongAudience, "no expiry": noExpiry, "no tenant": noTenant,
	} {
		if _, err := v.Verify(context.Background(), host.sign(t, claims)); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
}

func TestTrustedIssuers_RefusesAnHMACTokenSignedWithAPublicKey(t *testing.T) {
	v, _, _, host := twoIssuerVerifier(t)
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, hostUserClaims(host))
	tok.Header["kid"] = host.kid
	s, err := tok.SignedString([]byte("public-key-bytes"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.Verify(context.Background(), s); err == nil {
		t.Fatal("an HMAC token signed with the issuer's public key is accepted")
	}
}

func TestTrustedIssuers_AnExchangeOnlyIssuerOpensNoSession(t *testing.T) {
	v, _, _, host := twoIssuerVerifier(t, IssuerUseTokenExchange)
	tok := host.sign(t, hostUserClaims(host))

	if _, err := v.Verify(context.Background(), tok); !errors.Is(err, ErrJWTNotASession) {
		t.Fatalf("a token from an exchange-only issuer opens no session: %v", err)
	}
	c, err := v.VerifyFor(context.Background(), tok, IssuerUseTokenExchange)
	if err != nil || c.UserID != "myapp:4f1c0d2e-0000-4000-8000-000000000001" {
		t.Fatalf("the same token is accepted for an exchange: %+v %v", c, err)
	}
}

func TestTrustedIssuers_TheConfiguredHostIssuerOpensSessionsOnTheDaemon(t *testing.T) {
	host := newECIssuer(t, "host-1")
	cfg := &config.Config{}
	cfg.Auth.Enabled = true
	cfg.Auth.Issuers = []config.TrustedIssuer{{
		ID: "myapp", Issuer: host.issuer(), JWKSURL: host.issuer() + "/.well-known/jwks.json",
		Audience: "authenticated", SubjectPrefix: "myapp:", TenantClaim: "app_metadata.org_id",
	}}

	trusted, sets := trustedIssuers(cfg, nil)
	if len(trusted) != 1 || len(sets) != 1 {
		t.Fatalf("one issuer and one key set, got %d and %d", len(trusted), len(sets))
	}
	if err := sets[0].Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sets[0].Stop(context.Background()) })

	c, err := NewMultiIssuerVerifier(time.Minute, trusted...).Verify(context.Background(), host.sign(t, hostUserClaims(host)))
	if err != nil || c.UserID != "myapp:4f1c0d2e-0000-4000-8000-000000000001" || c.Tenant != "myapp:org_82" {
		t.Fatalf("the configured issuer's user acts on the daemon under its namespace: %+v %v", c, err)
	}
}
