package publicapi

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestEndUserToken(t *testing.T) {
	key := DeriveTokenKey([]byte("daemon-secret"))
	now := time.Unix(1_800_000_000, 0)
	c := EndUserClaims{ProjectID: "p1", EndUserID: "u1", Exp: now.Add(TokenLifetime).Unix()}
	tok := MintEndUserToken(key, c)
	if !strings.HasPrefix(tok, TokenPrefix) {
		t.Fatalf("token prefix: %q", tok)
	}
	got, err := VerifyEndUserToken(key, tok, now)
	if err != nil || got != c {
		t.Fatalf("roundtrip: %+v %v", got, err)
	}

	body, sig, _ := strings.Cut(strings.TrimPrefix(tok, TokenPrefix), ".")
	other := MintEndUserToken(key, EndUserClaims{ProjectID: "p2", EndUserID: "u1", Exp: c.Exp})
	otherBody, _, _ := strings.Cut(strings.TrimPrefix(other, TokenPrefix), ".")
	for name, bad := range map[string]string{
		"payload swapped":   TokenPrefix + otherBody + "." + sig,
		"signature dropped": TokenPrefix + body + ".",
		"no prefix":         strings.TrimPrefix(tok, TokenPrefix),
		"dk_ key":           "dk_" + body,
		"preview-style hex": "3f2a9c1e5b7d4e8a9c217d4e5f6a8b90",
		"empty":             "",
	} {
		if _, err := VerifyEndUserToken(key, bad, now); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := VerifyEndUserToken(DeriveTokenKey([]byte("another-daemon")), tok, now); !errors.Is(err, ErrBadToken) {
		t.Errorf("token from another secret: %v", err)
	}
	if _, err := VerifyEndUserToken(key, tok, now.Add(TokenLifetime)); !errors.Is(err, ErrExpiredToken) {
		t.Errorf("expired token: %v", err)
	}
	if string(DeriveTokenKey([]byte("daemon-secret"))) == "daemon-secret" {
		t.Error("derived key must differ from the daemon secret")
	}
}

func TestEndUserToken_OnlyItsOwnSpellingIsAccepted(t *testing.T) {
	key := DeriveTokenKey([]byte("secret"))
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	for i := 0; i < 64; i++ {
		tok := MintEndUserToken(key, EndUserClaims{ProjectID: "p", EndUserID: fmt.Sprintf("u%d", i), Exp: time.Now().Add(time.Hour).Unix()})
		last := strings.IndexByte(alphabet, tok[len(tok)-1])
		respelled := tok[:len(tok)-1] + string(alphabet[last^1])
		if _, err := VerifyEndUserToken(key, respelled, time.Now()); err == nil {
			t.Fatalf("a token spelled differently was accepted: %q for %q", respelled, tok)
		}
	}
}
