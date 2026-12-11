package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/platform/config"
)

func TestEnsureBackgroundAPIKey_MintsOnceThenReuses(t *testing.T) {
	calls := 0
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/auth/keys" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer alice-access-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		calls++
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"key":    map[string]any{"id": "k1"},
			"secret": "test-secret-abc",
		})
	}))
	defer auth.Close()

	d := &Daemon{cfg: &config.Config{Background: config.Background{AuthURL: auth.URL}}}

	first := d.ensureBackgroundAPIKey("alice", "alice-access-token")
	if first != "test-secret-abc" {
		t.Fatalf("first call must mint and return the secret, got %q", first)
	}
	if calls != 1 {
		t.Fatalf("expected exactly one mint call, got %d", calls)
	}

	second := d.ensureBackgroundAPIKey("alice", "alice-access-token")
	if second != "" {
		t.Fatalf("second call must not mint again, got %q", second)
	}
	if calls != 1 {
		t.Fatalf("mint must not be called twice, got %d", calls)
	}
}

func TestEnsureBackgroundAPIKey_NoAccessTokenIsNoOp(t *testing.T) {
	d := &Daemon{cfg: &config.Config{Background: config.Background{AuthURL: "http://unused"}}}
	if got := d.ensureBackgroundAPIKey("alice", ""); got != "" {
		t.Fatalf("no access token must not attempt a mint, got %q", got)
	}
	if got := d.ensureBackgroundAPIKey("", "some-token"); got != "" {
		t.Fatalf("no user id must not attempt a mint, got %q", got)
	}
}

func TestKeepAnsweringWhenAway_NeverForAVisitorAndNeverOnEveryRequestAfterAFailure(t *testing.T) {
	var calls atomic.Int32
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer auth.Close()
	d := &Daemon{cfg: &config.Config{Background: config.Background{AuthURL: auth.URL}}}
	h := d.keepAnsweringWhenAway(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	send := func(user string) {
		req := httptest.NewRequest(http.MethodGet, "/api/owner/alerts", nil).WithContext(withUserID(t.Context(), user))
		req.Header.Set("Authorization", "Bearer some-access-token")
		h.ServeHTTP(httptest.NewRecorder(), req)
	}
	send(embedUserPrefix + "visitor")
	time.Sleep(200 * time.Millisecond)
	if calls.Load() != 0 {
		t.Fatal("an account's visitor never gets a background key")
	}
	t.Cleanup(func() { bgKeyTried.Delete("bob") })
	for i := 0; i < 5; i++ {
		send("bob")
		time.Sleep(50 * time.Millisecond)
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("a key that could not be made is tried again later, not on every request: %d", n)
	}
}
