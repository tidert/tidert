package mcpoauth

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestGetToken_RefreshesExpiredAndPersists(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	past := time.Now().UTC().Unix() - 10 // already expired

	if err := s.SetManual(ctx, "u1", "prov", &Token{AccessToken: "old", RefreshToken: "R1", ExpiresAt: past}); err != nil {
		t.Fatalf("set: %v", err)
	}

	var calls int32
	s.RegisterRefresher("prov", func(_ context.Context, refreshToken string) (*Token, error) {
		atomic.AddInt32(&calls, 1)
		if refreshToken != "R1" {
			t.Errorf("refresh got %q, want R1", refreshToken)
		}
		return &Token{AccessToken: "new", RefreshToken: "R2", ExpiresAt: time.Now().UTC().Unix() + 3600}, nil
	})

	got, err := s.GetToken(ctx, "u1", "prov")
	if err != nil {
		t.Fatalf("GetToken: %v", err)
	}
	if got == nil || got.AccessToken != "new" {
		t.Fatalf("want fresh token 'new', got %+v", got)
	}
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("refresher called %d times, want 1", calls)
	}
	// Persisted: a second read returns the fresh token WITHOUT refreshing again.
	got2, err := s.GetToken(ctx, "u1", "prov")
	if err != nil || got2 == nil || got2.AccessToken != "new" {
		t.Fatalf("second read: %+v err=%v", got2, err)
	}
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("refresher called again (%d) — fresh token not persisted", calls)
	}
}

func TestGetToken_RefreshFailureReturnsNoToken(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	past := time.Now().UTC().Unix() - 10

	_ = s.SetManual(ctx, "u1", "prov", &Token{AccessToken: "old", RefreshToken: "R1", ExpiresAt: past})
	s.RegisterRefresher("prov", func(_ context.Context, _ string) (*Token, error) {
		return nil, errors.New("invalid_grant")
	})

	got, err := s.GetToken(ctx, "u1", "prov")
	if err == nil {
		t.Fatal("want error when refresh fails, got nil")
	}
	if got != nil {
		t.Fatalf("want no token on refresh failure, got %+v", got)
	}
}

func TestGetToken_ValidTokenNotRefreshed(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	future := time.Now().UTC().Unix() + 3600 // healthy

	_ = s.SetManual(ctx, "u1", "prov", &Token{AccessToken: "good", RefreshToken: "R1", ExpiresAt: future})
	var calls int32
	s.RegisterRefresher("prov", func(_ context.Context, _ string) (*Token, error) {
		atomic.AddInt32(&calls, 1)
		return &Token{AccessToken: "new"}, nil
	})

	got, err := s.GetToken(ctx, "u1", "prov")
	if err != nil || got == nil || got.AccessToken != "good" {
		t.Fatalf("want unchanged 'good', got %+v err=%v", got, err)
	}
	if atomic.LoadInt32(&calls) != 0 {
		t.Fatalf("refresher called %d times for a valid token, want 0", calls)
	}
}

func TestGetToken_NoRefresherReturnsStored(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	past := time.Now().UTC().Unix() - 10

	_ = s.SetManual(ctx, "u1", "prov", &Token{AccessToken: "old", ExpiresAt: past})
	// No refresher registered: behaviour unchanged — return the stored token.
	got, err := s.GetToken(ctx, "u1", "prov")
	if err != nil || got == nil || got.AccessToken != "old" {
		t.Fatalf("want stored 'old' unchanged, got %+v err=%v", got, err)
	}
}
