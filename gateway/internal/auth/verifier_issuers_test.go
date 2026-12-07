package auth

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

type ecIssuer struct {
	iss string
	key *ecdsa.PrivateKey
	url string
}

func newECIssuer(t *testing.T, iss, kid string) ecIssuer {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	point, _ := key.PublicKey.ECDH()
	raw := point.Bytes()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "EC", "crv": "P-256", "alg": "ES256", "use": "sig", "kid": kid,
			"x": base64.RawURLEncoding.EncodeToString(raw[1:33]),
			"y": base64.RawURLEncoding.EncodeToString(raw[33:]),
		}}})
	}))
	t.Cleanup(srv.Close)
	return ecIssuer{iss: iss, key: key, url: srv.URL}
}

func (e ecIssuer) sign(t *testing.T, kid string, claims jwt.MapClaims) string {
	t.Helper()
	now := time.Now()
	base := jwt.MapClaims{"iss": e.iss, "sub": "user-1", "iat": now.Unix(), "exp": now.Add(time.Minute).Unix()}
	for k, v := range claims {
		base[k] = v
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodES256, base)
	tok.Header["kid"] = kid
	s, err := tok.SignedString(e.key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestVerifier_EachIssuerIsCheckedWithItsOwnKeysAndAudience(t *testing.T) {
	runtime := newECIssuer(t, "https://runtime.test", "rt")
	app := newECIssuer(t, "https://auth.app.test", "app")
	v, err := NewMultiIssuerVerifier(context.Background(), []Issuer{
		{Issuer: runtime.iss, JWKSURL: runtime.url, Audience: "runtime-gateway"},
		{Issuer: app.iss, JWKSURL: app.url},
	})
	if err != nil {
		t.Fatal(err)
	}

	p, err := v.Verify(runtime.sign(t, "rt", jwt.MapClaims{"aud": "runtime-gateway"}))
	if err != nil || p.UserID != "user-1" || len(p.Roles) != 0 {
		t.Fatalf("a runtime token for the gateway is accepted: %v %+v", err, p)
	}
	if _, err := v.Verify(runtime.sign(t, "rt", jwt.MapClaims{"aud": "fluxrt", "sub": "user-2"})); err == nil {
		t.Fatal("a runtime token meant for the runtime itself is refused")
	}
	if _, err := v.Verify(runtime.sign(t, "rt", jwt.MapClaims{"sub": "user-3"})); err == nil {
		t.Fatal("a runtime token without audience is refused")
	}
	if _, err := v.Verify(app.sign(t, "app", jwt.MapClaims{"sub": "user-4"})); err != nil {
		t.Fatalf("the app's own token needs no audience here: %v", err)
	}

	forged := app
	forged.iss = runtime.iss
	if _, err := v.Verify(forged.sign(t, "app", jwt.MapClaims{"aud": "runtime-gateway", "sub": "user-5"})); err == nil {
		t.Fatal("a token naming the runtime but signed by another issuer's key is refused")
	}
	stranger := newECIssuer(t, "https://stranger.test", "s")
	if _, err := v.Verify(stranger.sign(t, "s", jwt.MapClaims{"sub": "user-6"})); err == nil {
		t.Fatal("an unknown issuer is refused")
	}
}

func TestVerifier_SymmetricTokensAreRefused(t *testing.T) {
	runtime := newECIssuer(t, "https://runtime.test", "rt")
	v, err := NewMultiIssuerVerifier(context.Background(), []Issuer{{Issuer: runtime.iss, JWKSURL: runtime.url}})
	if err != nil {
		t.Fatal(err)
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"iss": runtime.iss, "sub": "u", "iat": time.Now().Unix()})
	tok.Header["kid"] = "rt"
	s, _ := tok.SignedString([]byte("shared"))
	if _, err := v.Verify(s); err == nil {
		t.Fatal("HS256 is never accepted")
	}
}

func TestParseIssuers(t *testing.T) {
	got, err := ParseIssuers(`[{"issuer":"https://rt","jwks_url":"https://rt/.well-known/jwks.json","audience":"runtime-gateway"}]`)
	if err != nil || len(got) != 1 || got[0].Audience != "runtime-gateway" {
		t.Fatalf("%v %+v", err, got)
	}
	if _, err := ParseIssuers(`{"issuer":1}`); err == nil {
		t.Fatal("a malformed list is refused")
	}
	if got, err := ParseIssuers(" "); err != nil || got != nil {
		t.Fatal("empty means none")
	}
}
