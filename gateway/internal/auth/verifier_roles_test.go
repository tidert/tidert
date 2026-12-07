package auth

import (
	"context"
	"testing"

	"github.com/golang-jwt/jwt/v5"
)

func TestVerifier_RolesAreReadWhereTheIssuerPutsThem(t *testing.T) {
	keycloak := newECIssuer(t, "https://kc.test/realms/acme", "kc")
	auth0 := newECIssuer(t, "https://acme.auth0.test/", "a0")
	plain := newECIssuer(t, "https://plain.test", "p")
	v, err := NewMultiIssuerVerifier(context.Background(), []Issuer{
		{Issuer: keycloak.iss, JWKSURL: keycloak.url, RolesClaim: "realm_access.roles", AdminRoles: []string{"gateway-admin"}},
		{Issuer: auth0.iss, JWKSURL: auth0.url, RolesClaim: "https://acme.com/roles"},
		{Issuer: plain.iss, JWKSURL: plain.url},
	})
	if err != nil {
		t.Fatal(err)
	}
	p, err := v.Verify(keycloak.sign(t, "kc", jwt.MapClaims{"realm_access": map[string]any{"roles": []string{"gateway-admin", "user"}}}))
	if err != nil || !p.IsAdmin() {
		t.Fatalf("keycloak admin: %v %+v", err, p)
	}
	p, _ = v.Verify(keycloak.sign(t, "kc", jwt.MapClaims{"sub": "u2", "realm_access": map[string]any{"roles": []string{"admin"}}}))
	if p.IsAdmin() {
		t.Fatal("only the configured admin role gives admin")
	}
	p, _ = v.Verify(auth0.sign(t, "a0", jwt.MapClaims{"https://acme.com/roles": []string{"admin"}}))
	if !p.IsAdmin() {
		t.Fatal("a namespaced claim with a dotted URL is read whole")
	}
	p, _ = v.Verify(plain.sign(t, "p", jwt.MapClaims{"roles": []string{"developer"}}))
	if p.IsAdmin() {
		t.Fatal("a developer role is no admin unless configured")
	}
}

func TestAdminKey_ASecretOfTheOperatorIsAnAdmin(t *testing.T) {
	v := &Verifier{}
	if err := v.SetAdminKey("short"); err == nil {
		t.Fatal("a short admin key is refused")
	}
	key := "op-0123456789abcdef0123456789abcdef"
	if err := v.SetAdminKey(key); err != nil {
		t.Fatal(err)
	}
	p, err := v.Verify(key)
	if err != nil || !p.IsAdmin() || p.TokenType != "admin_key" {
		t.Fatalf("%v %+v", err, p)
	}
	if _, err := v.Verify(key + "x"); err == nil {
		t.Fatal("another string is not the admin key")
	}
}
