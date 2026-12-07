package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func testIssuer(t *testing.T) (*Verifier, func(claims jwt.MapClaims) string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	jwks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "kid": "k1", "alg": "RS256", "use": "sig",
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
		}}})
	}))
	t.Cleanup(jwks.Close)
	v, err := NewVerifier(context.Background(), jwks.URL, "https://auth.test", nil)
	if err != nil {
		t.Fatal(err)
	}
	sign := func(claims jwt.MapClaims) string {
		now := time.Now()
		base := jwt.MapClaims{"iss": "https://auth.test", "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(), "type": "access"}
		for k, val := range claims {
			if val == nil {
				delete(base, k)
				continue
			}
			base[k] = val
		}
		tok := jwt.NewWithClaims(jwt.SigningMethodRS256, base)
		tok.Header["kid"] = "k1"
		s, err := tok.SignedString(key)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	return v, sign
}

func TestVerifier_AnEmbedVisitorIsBilledToTheOwnerWithNoRole(t *testing.T) {
	v, sign := testIssuer(t)
	p, err := v.Verify(sign(jwt.MapClaims{"sub": "owner-1", "email": "o@x.com", "roles": []string{"admin"}}))
	if err != nil || p.UserID != "owner-1" || p.EmbedUser != "" || len(p.Roles) != 1 {
		t.Fatalf("an ordinary token is unchanged: %+v %v", p, err)
	}
	p, err = v.Verify(sign(jwt.MapClaims{"sub": "eu_marie", "token_use": "embed_user", "owner": "owner-1", "roles": []string{"admin"}, "email": "x@y.z"}))
	if err != nil || p.UserID != "owner-1" || p.EmbedUser != "eu_marie" || len(p.Roles) != 0 || p.Email != "" {
		t.Fatalf("a visitor spends on the owner's account, never with a role: %+v %v", p, err)
	}
	p, err = v.Verify(sign(jwt.MapClaims{"sub": "eu_ana", "token_use": "embed_user", "owner": "owner-1", "owner_roles": []string{"admin"}, "roles": []string{"superuser"}}))
	if err != nil || !p.IsAdmin() || len(p.Roles) != 1 || p.Roles[0] != "admin" {
		t.Fatalf("a visitor's usage follows the owner's own rules, never the roles the visitor token claims: %+v %v", p, err)
	}
	for name, claims := range map[string]jwt.MapClaims{
		"no owner":           {"sub": "eu_marie", "token_use": "embed_user"},
		"its own owner":      {"sub": "eu_marie", "token_use": "embed_user", "owner": "eu_marie"},
		"a visitor as owner": {"sub": "eu_marie", "token_use": "embed_user", "owner": "eu_bob"},
		"not a visitor id":   {"sub": "owner-2", "token_use": "embed_user", "owner": "owner-1"},
	} {
		if _, err := v.Verify(sign(claims)); err == nil {
			t.Errorf("%s: an incomplete visitor token is refused", name)
		}
	}
}

func TestVerifier_ATokenThatNeverExpiresIsRefusedOnceTheSettingIsOn(t *testing.T) {
	v, sign := testIssuer(t)
	forever := jwt.MapClaims{"sub": "owner-1", "email": "o@x.com", "exp": nil}
	if _, err := v.Verify(sign(forever)); err != nil {
		t.Fatalf("until the setting is on, an old token keeps working: %v", err)
	}
	t.Setenv("GATEWAY_REQUIRE_TOKEN_EXP", "true")
	v2, sign2 := testIssuer(t)
	if _, err := v2.Verify(sign2(jwt.MapClaims{"sub": "owner-1", "email": "o@x.com", "exp": nil})); err == nil {
		t.Fatal("a token that never expires is refused")
	}
	if _, err := v2.Verify(sign2(jwt.MapClaims{"sub": "owner-1", "email": "o@x.com", "exp": time.Now().Add(15 * time.Minute).Unix()})); err != nil {
		t.Fatalf("a token with an expiry works: %v", err)
	}
}

func TestVerifier_ARevokedTokenIsRefusedEvenWhenItWasCached(t *testing.T) {
	v, sign := testIssuer(t)
	prev := revokedTokens
	revokedTokens = &revocationFeed{jtis: map[string]int64{}}
	t.Cleanup(func() { revokedTokens = prev })
	stolen := sign(jwt.MapClaims{"sub": "owner-1", "jti": "jti-stolen"})
	if _, err := v.Verify(stolen); err != nil {
		t.Fatal(err)
	}
	revokedTokens.add([]revocationItem{{JTI: "jti-stolen", ExpiresAt: 253402300799, RevokedAt: time.Now().Unix()}}, time.Now())
	if _, err := v.Verify(stolen); err == nil {
		t.Fatal("a token revoked after it was cached is refused at once")
	}
	if _, err := v.Verify(sign(jwt.MapClaims{"sub": "owner-1", "jti": "jti-kept"})); err != nil {
		t.Fatalf("other tokens keep working: %v", err)
	}
	if got := revocationFeedURL("https://auth.example.com/.well-known/jwks.json"); got != "https://auth.example.com/auth/revocations" {
		t.Fatalf("the feed lives next to the keys: %s", got)
	}
}

func TestVerifier_AUserLoggedOutEverywhereLosesOlderTokensEvenCached(t *testing.T) {
	v, sign := testIssuer(t)
	prev := revokedTokens
	revokedTokens = &revocationFeed{jtis: map[string]int64{}, cutoffs: map[string]int64{}}
	t.Cleanup(func() { revokedTokens = prev })
	cut := time.Now().Unix()
	old := sign(jwt.MapClaims{"sub": "owner-1", "iat": cut - 120, "jti": "old"})
	if _, err := v.Verify(old); err != nil {
		t.Fatal(err)
	}
	revokedTokens.mu.Lock()
	revokedTokens.cutoffs["owner-1"] = cut
	revokedTokens.mu.Unlock()
	if _, err := v.Verify(old); err == nil {
		t.Fatal("a token issued before the cutoff is refused, even from the cache")
	}
	if _, err := v.Verify(sign(jwt.MapClaims{"sub": "owner-1", "iat": cut - 4, "jti": "new"})); err != nil {
		t.Fatalf("a token issued right after, backdated by five seconds, works: %v", err)
	}
}
