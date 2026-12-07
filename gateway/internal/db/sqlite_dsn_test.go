package db

import (
	"strings"
	"testing"
)

func TestSQLite_TheDSNAsksForWALAWaitOnLocksAndImmediateWrites(t *testing.T) {
	got := sqlitePath("sqlite:/data/gateway.db")
	for _, want := range []string{"journal_mode(WAL)", "busy_timeout(10000)", "foreign_keys(1)", "_txlock=immediate"} {
		if !strings.Contains(got, want) {
			t.Fatalf("%s is missing from %s", want, got)
		}
	}
	if got := sqlitePath("sqlite:/data/gateway.db?_txlock=deferred"); strings.Contains(got, "immediate") {
		t.Fatalf("an explicit choice is kept: %s", got)
	}
}
