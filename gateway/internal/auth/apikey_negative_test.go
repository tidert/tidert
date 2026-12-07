package auth

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type countingStore struct{ queries atomic.Int64 }

type noRow struct{}

func (noRow) Scan(...any) error { return pgx.ErrNoRows }

func (s *countingStore) QueryRow(context.Context, string, ...any) pgx.Row {
	s.queries.Add(1)
	return noRow{}
}

func (s *countingStore) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, nil
}

func TestAPIKeyVerifier_AnUnknownKeyTriedAgainDoesNotReachTheDatabase(t *testing.T) {
	store := &countingStore{}
	v, err := NewAPIKeyVerifier(context.Background(), store)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	for i := 0; i < 50; i++ {
		if _, err := v.Verify(APIKeyPrefix + "not-a-real-key"); err == nil {
			t.Fatal("an unknown key is refused")
		}
	}
	if n := store.queries.Load(); n != 1 {
		t.Fatalf("50 tries of one unknown key queried the database %d times", n)
	}
}
