package userauth

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "ua.db")
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	s := NewStore(db)
	if err := s.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return s
}

func TestSaveDoesNotBlankAccessToken(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)

	if err := s.Upsert(ctx, UserToken{UserID: "u1", AccessToken: "AT-good", ExpiresAt: time.Now().Add(24 * time.Hour)}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	mgr := NewManager(s, nil)
	if err := mgr.Save(ctx, "u1", "RT-new"); err != nil {
		t.Fatalf("save: %v", err)
	}

	row, ok := s.Get(ctx, "u1")
	if !ok {
		t.Fatal("row gone after Save")
	}
	if row.AccessToken != "AT-good" {
		t.Errorf("access token = %q, want AT-good (Save must preserve it)", row.AccessToken)
	}
	if row.RefreshToken != "RT-new" {
		t.Errorf("refresh token = %q, want RT-new", row.RefreshToken)
	}
}

func TestUpsertWithAccessTokenUpdatesIt(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	if err := s.Upsert(ctx, UserToken{UserID: "u1", AccessToken: "AT-1", RefreshToken: "RT-1", ExpiresAt: time.Now().Add(24 * time.Hour)}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := s.Upsert(ctx, UserToken{UserID: "u1", AccessToken: "AT-2", ExpiresAt: time.Now().Add(24 * time.Hour)}); err != nil {
		t.Fatalf("update: %v", err)
	}
	row, _ := s.Get(ctx, "u1")
	if row.AccessToken != "AT-2" {
		t.Errorf("access token = %q, want AT-2", row.AccessToken)
	}
	if row.RefreshToken != "RT-1" {
		t.Errorf("refresh token = %q, want RT-1 preserved", row.RefreshToken)
	}
}

func TestToken_PrefersAPIKeyExchangeOverRefreshToken(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	var hitPath string
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitPath = r.URL.Path
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "AT-fresh", "expires_in": 3600, "user_id": "u1"})
	}))
	defer auth.Close()

	if err := s.Upsert(ctx, UserToken{UserID: "u1", APIKey: "test-key-1", RefreshToken: "RT-1"}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	mgr := NewManager(s, NewClient(auth.URL))
	got, err := mgr.Token(ctx, "u1")
	if err != nil {
		t.Fatalf("Token: %v", err)
	}
	if got != "AT-fresh" {
		t.Fatalf("access token = %q, want AT-fresh", got)
	}
	if hitPath != "/auth/keys/token" {
		t.Fatalf("a stored api key must be exchanged via /auth/keys/token, hit %q instead", hitPath)
	}
}

func TestToken_FallsBackToRefreshTokenWhenNoAPIKey(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	var hitPath string
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitPath = r.URL.Path
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "AT-fresh", "expires_in": 3600, "user_id": "u1"})
	}))
	defer auth.Close()

	if err := s.Upsert(ctx, UserToken{UserID: "u1", RefreshToken: "RT-1"}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	mgr := NewManager(s, NewClient(auth.URL))
	got, err := mgr.Token(ctx, "u1")
	if err != nil {
		t.Fatalf("Token: %v", err)
	}
	if got != "AT-fresh" {
		t.Fatalf("access token = %q, want AT-fresh", got)
	}
	if hitPath != "/auth/refresh" {
		t.Fatalf("no api key stored must fall back to /auth/refresh, hit %q instead", hitPath)
	}
}

func TestSaveAPIKeyDoesNotBlankAccessToken(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)

	if err := s.Upsert(ctx, UserToken{UserID: "u1", AccessToken: "AT-good", ExpiresAt: time.Now().Add(24 * time.Hour)}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	mgr := NewManager(s, nil)
	if err := mgr.SaveAPIKey(ctx, "u1", "test-key-new"); err != nil {
		t.Fatalf("save: %v", err)
	}

	row, ok := s.Get(ctx, "u1")
	if !ok {
		t.Fatal("row gone after SaveAPIKey")
	}
	if row.AccessToken != "AT-good" {
		t.Errorf("access token = %q, want AT-good (SaveAPIKey must preserve it)", row.AccessToken)
	}
	if row.APIKey != "test-key-new" {
		t.Errorf("api key = %q, want test-key-new", row.APIKey)
	}
}

func TestToken_RunsAtOnceRenewOnceAndATokenWithoutLifetimeIsReused(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	var refreshes atomic.Int32
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := refreshes.Add(1)
		time.Sleep(30 * time.Millisecond)
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": fmt.Sprintf("AT-%d", n), "refresh_token": fmt.Sprintf("RT-%d", n+1), "expires_in": 0})
	}))
	defer auth.Close()
	if err := s.Upsert(ctx, UserToken{UserID: "u1", RefreshToken: "RT-1"}); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(s, NewClient(auth.URL))
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if tok, err := mgr.Token(ctx, "u1"); err != nil || tok != "AT-1" {
				t.Errorf("every run gets the one fresh token: %q %v", tok, err)
			}
		}()
	}
	wg.Wait()
	if n := refreshes.Load(); n != 1 {
		t.Fatalf("twenty runs at once renew once, so a rotated refresh token is never presented twice: %d", n)
	}
	if tok, _ := mgr.Token(ctx, "u1"); tok != "AT-1" || refreshes.Load() != 1 {
		t.Fatal("a token whose lifetime is not given is reused, not renewed at every call")
	}
}

func TestToken_ARefusedRefreshTokenIsDroppedNotRetriedForever(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	var calls atomic.Int32
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer auth.Close()
	if err := s.Upsert(ctx, UserToken{UserID: "u1", RefreshToken: "RT-dead"}); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(s, NewClient(auth.URL))
	for i := 0; i < 5; i++ {
		_, _ = mgr.Token(ctx, "u1")
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("a refused refresh token is presented once, then dropped: %d calls", n)
	}
	if row, _ := s.Get(ctx, "u1"); row.RefreshToken != "" {
		t.Fatal("the dead refresh token is no longer stored")
	}
}

func TestSeparateSessions_TheBackgroundOpensItsOwnSessionOnceForATokenItSharedWithTheDaemon(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	var forks atomic.Int32
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if r.URL.Path != "/auth/sessions/fork" {
			w.WriteHeader(404)
			return
		}
		if body["refresh_token"] == "RT-dead" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		forks.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "AT", "refresh_token": "own-" + body["refresh_token"], "expires_in": 3600})
	}))
	defer auth.Close()
	_ = s.Upsert(ctx, UserToken{UserID: "shared", RefreshToken: "RT-shared"})
	_ = s.Upsert(ctx, UserToken{UserID: "keyed", RefreshToken: "RT-keyed", APIKey: "dk_x"})
	_ = s.Upsert(ctx, UserToken{UserID: "mine", RefreshToken: "RT-mine", OwnSession: true})
	_ = s.Upsert(ctx, UserToken{UserID: "dead", RefreshToken: "RT-dead"})
	mgr := NewManager(s, NewClient(auth.URL))

	n, err := mgr.SeparateSessions(ctx, "fluxrt-background")
	if err != nil || n != 1 || forks.Load() != 1 {
		t.Fatalf("only the token shared with the daemon gets a session of its own: %d %v %d", n, err, forks.Load())
	}
	for user, want := range map[string]string{"shared": "own-RT-shared", "keyed": "RT-keyed", "mine": "RT-mine", "dead": ""} {
		if row, _ := s.Get(ctx, user); row.RefreshToken != want {
			t.Fatalf("%s holds %q, want %q", user, row.RefreshToken, want)
		}
	}
	if n, _ := mgr.SeparateSessions(ctx, "fluxrt-background"); n != 0 || forks.Load() != 1 {
		t.Fatal("a second start forks nothing more")
	}
	_ = mgr.Save(ctx, "new", "RT-forked-by-daemon")
	if row, _ := s.Get(ctx, "new"); !row.OwnSession {
		t.Fatal("a token the daemon already forked for the background is its own")
	}
}
