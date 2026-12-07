package dbaccess

import (
	"context"
	"testing"
	"time"
)

const sensitiveSchemaTestDSN = "postgres://postgres:postgres@127.0.0.1:5433/postgres?sslmode=disable"

func setupSensitiveSchemaFixture(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rw, err := Open(ctx, ConnConfig{Kind: "postgres", DSN: sensitiveSchemaTestDSN, Security: SecurityPolicy{Mode: "read_write"}})
	if err != nil {
		t.Skip("pg unreachable:", err)
	}
	defer rw.Close()
	drop := `DROP TABLE IF EXISTS employees`
	if _, err := rw.Query(ctx, drop); err != nil {
		t.Fatalf("fixture drop: %v", err)
	}
	for _, stmt := range []string{
		`CREATE TABLE employees(id int, pay_tier text, name text)`,
		`INSERT INTO employees VALUES (1, 'ULTRA-SECRET-EXEC-TIER', 'Alice')`,
	} {
		if _, err := rw.Query(ctx, stmt); err != nil {
			t.Fatalf("fixture setup %q: %v", stmt, err)
		}
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cl, err := Open(ctx, ConnConfig{Kind: "postgres", DSN: sensitiveSchemaTestDSN, Security: SecurityPolicy{Mode: "read_write"}})
		if err != nil {
			return
		}
		defer cl.Close()
		_, _ = cl.Query(ctx, drop)
	})
}

func TestSensitiveColumns_SchemaSampleValuesNeverSampleSensitiveColumn(t *testing.T) {
	setupSensitiveSchemaFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db, err := Open(ctx, ConnConfig{
		Kind: "postgres", DSN: sensitiveSchemaTestDSN, SampleValues: true,
		Security: SecurityPolicy{Mode: "read_only", SensitiveColumns: []string{"pay_tier"}},
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()

	cat, err := db.Schema(ctx)
	if err != nil {
		t.Fatalf("schema: %v", err)
	}
	for _, tbl := range cat.Tables {
		if tbl.Name != "employees" {
			continue
		}
		for _, c := range tbl.Columns {
			if c.Name != "pay_tier" {
				continue
			}
			if len(c.Samples) > 0 {
				t.Fatalf("sample_values must never sample a column in SensitiveColumns, got %v", c.Samples)
			}
			if !c.Sensitive {
				t.Fatal("a column in SecurityPolicy.SensitiveColumns must be flagged Sensitive in Schema() output")
			}
		}
	}
}
