package app

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/fluxrt/fluxrt/gateway/internal/config"
)

// issuer is an identity provider the gateway trusts in a test.
type issuer struct {
	iss string
	key *ecdsa.PrivateKey
	url string
}

func newIssuer(t *testing.T) *issuer {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	pub, _ := key.PublicKey.ECDH()
	raw := pub.Bytes()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "EC", "crv": "P-256", "alg": "ES256", "use": "sig", "kid": "k",
			"x": base64.RawURLEncoding.EncodeToString(raw[1:33]), "y": base64.RawURLEncoding.EncodeToString(raw[33:]),
		}}})
	}))
	t.Cleanup(srv.Close)
	return &issuer{iss: "https://id.test", key: key, url: srv.URL}
}

func (i *issuer) trust(c *config.Config) {
	c.AuthDisabled = false
	c.AuthIssuers = fmt.Sprintf(`[{"issuer":%q,"jwks_url":%q}]`, i.iss, i.url)
}

func (i *issuer) token(t *testing.T, sub string, extra ...any) string {
	t.Helper()
	now := time.Now()
	claims := jwt.MapClaims{"iss": i.iss, "sub": sub, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix()}
	for k := 0; k+1 < len(extra); k += 2 {
		claims[extra[k].(string)] = extra[k+1]
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodES256, claims)
	tok.Header["kid"] = "k"
	s, err := tok.SignedString(i.key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func bearer(tok string) []string { return []string{"Authorization", "Bearer " + tok} }
