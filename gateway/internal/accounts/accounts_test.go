package accounts

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tidert/tidert/gateway/internal/db/dbtest"
)

func TestPassword_IsStoredAsArgon2idAndChecked(t *testing.T) {
	h, err := hashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=19456,t=2,p=1$") || strings.Contains(h, "correct horse") {
		t.Fatal(h)
	}
	if ok, _ := checkPassword(h, "correct horse battery"); !ok {
		t.Fatal("right password refused")
	}
	if ok, _ := checkPassword(h, "correct horse batterY"); ok {
		t.Fatal("wrong password accepted")
	}
	h2, _ := hashPassword("correct horse battery")
	if h == h2 {
		t.Fatal("same salt twice")
	}
	if _, err := checkPassword("$2a$10$abc", "x"); err == nil {
		t.Fatal("a hash of another kind was read")
	}
}

func TestCreateFirst_OnlyOneAccountEverComesFromSetup(t *testing.T) {
	pool, ctx := dbtest.Open(t)
	s := New(pool)
	if _, err := s.CreateFirst(ctx, "ab", "a long enough password"); !errors.Is(err, ErrInvalidUsername) {
		t.Fatalf("short username: %v", err)
	}
	if _, err := s.CreateFirst(ctx, "paul", "short"); !errors.Is(err, ErrWeakPassword) {
		t.Fatalf("short password: %v", err)
	}
	var wg sync.WaitGroup
	created := make(chan string, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if id, err := s.CreateFirst(ctx, "admin"+string(rune('a'+i)), "a long enough password"); err == nil {
				created <- id
			} else if !errors.Is(err, ErrAccountExists) {
				t.Errorf("unexpected: %v", err)
			}
		}(i)
	}
	wg.Wait()
	close(created)
	if n := len(created); n != 1 {
		t.Fatalf("%d first accounts", n)
	}
	if _, err := s.CreateFirst(ctx, "someone", "another long password"); !errors.Is(err, ErrAccountExists) {
		t.Fatalf("second account through setup: %v", err)
	}
	var n int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM gateway_dashboard_accounts`).Scan(&n)
	if n != 1 {
		t.Fatalf("%d accounts", n)
	}
}

func TestLogin_GivesASessionThatEndsAtLogoutOrExpiry(t *testing.T) {
	pool, ctx := dbtest.Open(t)
	s := New(pool)
	if _, err := s.CreateFirst(ctx, "admin", "a long enough password"); err != nil {
		t.Fatal(err)
	}
	token, exp, err := s.Login(ctx, "ADMIN", "a long enough password", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(token, SessionPrefix) || exp.Sub(time.Now()) > SessionTTL+time.Minute {
		t.Fatal(token[:len(SessionPrefix)], exp)
	}
	var stored string
	_ = pool.QueryRow(ctx, `SELECT token_hash FROM gateway_dashboard_sessions`).Scan(&stored)
	if stored == token || strings.Contains(stored, SessionPrefix) || len(stored) != 64 {
		t.Fatal("the session token itself is stored")
	}
	if u, _, ok := s.Session(token); !ok || u != "admin" {
		t.Fatalf("%q %v", u, ok)
	}
	if _, _, ok := s.Session(token + "x"); ok {
		t.Fatal("a forged token passed")
	}
	if err := s.Logout(ctx, token); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := s.Session(token); ok {
		t.Fatal("still signed in after logout")
	}
	token, _, _ = s.Login(ctx, "admin", "a long enough password", "127.0.0.1")
	s.now = func() time.Time { return time.Now().Add(SessionTTL + time.Second) }
	if _, _, ok := s.Session(token); ok {
		t.Fatal("an expired session passed")
	}
}

func TestLogin_StopsAfterFiveFailuresForAName(t *testing.T) {
	pool, ctx := dbtest.Open(t)
	s := New(pool)
	if _, err := s.CreateFirst(ctx, "admin", "a long enough password"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if _, _, err := s.Login(ctx, "admin", "wrong password 123", "10.0.0."+string(rune('1'+i))); !errors.Is(err, ErrBadCredentials) {
			t.Fatalf("try %d: %v", i, err)
		}
	}
	if _, _, err := s.Login(ctx, "admin", "a long enough password", "10.0.0.9"); !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("the right password after 5 failures from other addresses: %v", err)
	}
	if _, _, err := s.Login(ctx, "nobody", "wrong password 123", "10.0.0.1"); !errors.Is(err, ErrBadCredentials) {
		t.Fatalf("unknown user: %v", err)
	}
	s.now = func() time.Time { return time.Now().Add(failureWindow + time.Second) }
	if _, _, err := s.Login(ctx, "admin", "a long enough password", "10.0.0.9"); err != nil {
		t.Fatalf("after the window: %v", err)
	}
}

func TestLogin_AnUnknownNameAnswersLikeAWrongPassword(t *testing.T) {
	pool, ctx := dbtest.Open(t)
	s := New(pool)
	if _, err := s.CreateFirst(ctx, "admin", "a long enough password"); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	_, _, errKnown := s.Login(ctx, "admin", "wrong password 123", "10.1.0.1")
	known := time.Since(t0)
	t0 = time.Now()
	_, _, errUnknown := s.Login(ctx, "ghost", "wrong password 123", "10.1.0.2")
	unknown := time.Since(t0)
	if errKnown.Error() != errUnknown.Error() {
		t.Fatalf("%v / %v", errKnown, errUnknown)
	}
	if unknown < known/3 {
		t.Fatalf("an unknown name answers in %v, a known one in %v: the timing tells them apart", unknown, known)
	}
}

func TestSetup_IsFinishedOnceAndCanBeReopened(t *testing.T) {
	pool, ctx := dbtest.Open(t)
	s := New(pool)
	if st, err := s.SetupState(ctx); err != nil || st.Finished {
		t.Fatalf("%+v %v", st, err)
	}
	if err := s.FinishSetup(ctx, true, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishSetup(ctx, false, "admin"); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.SetupState(ctx); !st.Finished || st.Skipped {
		t.Fatalf("%+v", st)
	}
	if err := s.ReopenSetup(ctx); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.SetupState(ctx); st.Finished {
		t.Fatal("still finished")
	}
}
