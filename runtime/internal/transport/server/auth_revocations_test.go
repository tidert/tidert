package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/tidert/tidert/runtime/internal/platform/brand"
)

func TestRevocations_ARevokedTokenStopsOpeningSessionsOnceTheFeedIsRead(t *testing.T) {
	key := newRSAKey(t, "key-1")
	ts := newJWKSTestServer(t, key)
	v := makeVerifier(t, ts, ts.URL(), "")
	sign := func(jti string) string {
		return key.sign(t, jwt.MapClaims{"sub": "awa", "iss": ts.URL(), "iat": time.Now().Unix(), "type": "access", "jti": jti})
	}
	var mu sync.Mutex
	feed := []revocationItem{}
	down := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if down {
			w.WriteHeader(502)
			return
		}
		_ = json.NewEncoder(w).Encode(feed)
	}))
	defer srv.Close()
	prev := revokedTokens
	revokedTokens = &revocationFeed{jtis: map[string]int64{}}
	t.Cleanup(func() { revokedTokens = prev })

	stolen, kept := sign("jti-stolen"), sign("jti-kept")
	if _, err := v.Verify(context.Background(), stolen); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	feed = []revocationItem{{JTI: "jti-stolen", ExpiresAt: 253402300799, RevokedAt: time.Now().Unix()}}
	mu.Unlock()
	if err := revokedTokens.pull(context.Background(), srv.Client(), srv.URL); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Verify(context.Background(), stolen); !errors.Is(err, ErrJWTRevoked) {
		t.Fatalf("a revoked token opens no session anymore: %v", err)
	}
	if _, err := v.Verify(context.Background(), kept); err != nil {
		t.Fatalf("other tokens keep working: %v", err)
	}
	mu.Lock()
	down = true
	mu.Unlock()
	if err := revokedTokens.pull(context.Background(), srv.Client(), srv.URL); err == nil {
		t.Fatal("a feed that is down is reported")
	}
	if _, err := v.Verify(context.Background(), stolen); !errors.Is(err, ErrJWTRevoked) {
		t.Fatal("while the feed is down, what was revoked stays revoked")
	}
	if got := revocationFeedURL("https://auth.tidert.dev/.well-known/jwks.json", ""); got != "https://auth.tidert.dev/auth/revocations" {
		t.Fatalf("the feed lives next to the keys: %s", got)
	}
}

func TestRevocations_AfterAUserIsLoggedOutEverywhereOlderTokensStopAndNewOnesWork(t *testing.T) {
	key := newRSAKey(t, "key-1")
	ts := newJWKSTestServer(t, key)
	v := makeVerifier(t, ts, ts.URL(), "")
	cut := time.Now().Unix()
	sign := func(sub string, iat int64) string {
		return key.sign(t, jwt.MapClaims{"sub": sub, "iss": ts.URL(), "iat": iat, "type": "access", "jti": fmt.Sprintf("j-%s-%d", sub, iat)})
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if brand.Header(r.Header, "Service-Token") != "s3cret" {
			w.WriteHeader(403)
			return
		}
		_ = json.NewEncoder(w).Encode([]sessionCutoff{{UserID: "awa", NotBefore: cut}})
	}))
	defer srv.Close()
	prev := revokedTokens
	revokedTokens = &revocationFeed{jtis: map[string]int64{}, cutoffs: map[string]int64{}}
	t.Cleanup(func() { revokedTokens = prev })

	if err := revokedTokens.pullCutoffs(context.Background(), srv.Client(), srv.URL, "wrong"); err == nil {
		t.Fatal("the cutoffs are read only with the service secret")
	}
	if err := revokedTokens.pullCutoffs(context.Background(), srv.Client(), srv.URL, "s3cret"); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Verify(context.Background(), sign("awa", cut-120)); !errors.Is(err, ErrJWTRevoked) {
		t.Fatalf("a token issued before the user was logged out everywhere is refused: %v", err)
	}
	if _, err := v.Verify(context.Background(), sign("awa", cut-5+1)); err != nil {
		t.Fatalf("a token issued right after, backdated by the auth service's five seconds, works: %v", err)
	}
	if _, err := v.Verify(context.Background(), sign("koffi", cut-120)); err != nil {
		t.Fatalf("other users are not touched: %v", err)
	}
}

func TestJWT_AnEndlessTokenIsNotedOnceWhileStillAccepted(t *testing.T) {
	endlessTokensSeen = sync.Map{}
	claims := jwt.MapClaims{"sub": "ada", "type": "access", "jti": "old-endless"}
	noteEndlessToken("ada", claims)
	noteEndlessToken("ada", claims)
	n := 0
	endlessTokensSeen.Range(func(_, _ any) bool { n++; return true })
	if n != 1 {
		t.Fatalf("each endless token is noted once, not on every call: %d", n)
	}
}
