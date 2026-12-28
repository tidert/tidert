package db

import (
	"fmt"
	"strings"
	"testing"
	"time"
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

func TestSQLite_ACallIsFoundInTheCodeAndNeverInAText(t *testing.T) {
	for _, c := range []struct{ q, want string }{
		{"SELECT date_trunc('day', a) FROM t", "date_trunc("},
		{"SELECT 'extract(x)', to_char(a, 'YYYY') FROM t", "to_char("},
		{"SELECT 'it''s extract(x)' || split_part(a, ',', 1)", "split_part("},
		{"SELECT 'a'||cardinality(b)", "cardinality("},
		{"SELECT my_extract(a), 'extract(b)' FROM t", ""},
		{"SELECT 'extract(", ""},
		{"", ""},
	} {
		got := ""
		if loc := findCodeMatch(c.q, reCall); loc != nil {
			got = c.q[loc[0]:loc[1]]
		}
		if got != c.want {
			t.Errorf("%s: found %q, want %q", c.q, got, c.want)
		}
	}
}

func TestSQLite_ALongInsertIsTranslatedAtOnce(t *testing.T) {
	const rows, columns = 200, 15
	var sb strings.Builder
	sb.WriteString("INSERT INTO t VALUES ")
	for r := 0; r < rows; r++ {
		if r > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString("(")
		for c := 0; c < columns; c++ {
			if c > 0 {
				sb.WriteString(", ")
			}
			fmt.Fprintf(&sb, "$%d", r*columns+c+1)
		}
		sb.WriteString(")")
	}
	start := time.Now()
	st := translate(sb.String())
	if took := time.Since(start); took > time.Second {
		t.Fatalf("%d rows took %s", rows, took)
	}
	if st.err != nil || len(st.order) != rows*columns || st.order[len(st.order)-1] != rows*columns {
		t.Fatalf("%v, %d arguments", st.err, len(st.order))
	}
}
