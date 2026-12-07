package dbaccess

import (
	"context"
	"strings"
	"testing"
	"time"
)

const allowedTablesTestDSN = "postgres://postgres:postgres@127.0.0.1:5433/postgres?sslmode=disable"

func setupAllowedTablesFixture(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rw, err := Open(ctx, ConnConfig{Kind: "postgres", DSN: allowedTablesTestDSN, Security: SecurityPolicy{Mode: "read_write"}})
	if err != nil {
		t.Skip("pg unreachable:", err)
	}
	defer rw.Close()
	drop := []string{
		`DROP TABLE IF EXISTS orders`,
		`DROP TABLE IF EXISTS secret_payroll`,
		`DROP TABLE IF EXISTS "My Table"`,
	}
	for _, stmt := range drop {
		if _, err := rw.Query(ctx, stmt); err != nil {
			t.Fatalf("fixture setup %q: %v", stmt, err)
		}
	}
	for _, stmt := range []string{
		`CREATE TABLE orders(id int, total int)`,
		`CREATE TABLE secret_payroll(id int, salary int)`,
		`CREATE TABLE "My Table"(id int)`,
		`INSERT INTO orders VALUES (1, 100)`,
		`INSERT INTO secret_payroll VALUES (1, 999999)`,
		`INSERT INTO "My Table" VALUES (1)`,
	} {
		if _, err := rw.Query(ctx, stmt); err != nil {
			t.Fatalf("fixture setup %q: %v", stmt, err)
		}
	}
	// Shared local Postgres across the package's test files - leaving these
	// around shifts table-introspection ordering for unrelated tests
	// (module_live_test.go indexes cat.Tables[0] assuming a clean database).
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cl, err := Open(ctx, ConnConfig{Kind: "postgres", DSN: allowedTablesTestDSN, Security: SecurityPolicy{Mode: "read_write"}})
		if err != nil {
			return
		}
		defer cl.Close()
		for _, stmt := range drop {
			_, _ = cl.Query(ctx, stmt)
		}
	})
}

func openScoped(t *testing.T, allowed []string) DB {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db, err := Open(ctx, ConnConfig{Kind: "postgres", DSN: allowedTablesTestDSN,
		Security: SecurityPolicy{Mode: "read_only", AllowedTables: allowed}})
	if err != nil {
		t.Fatalf("open scoped conn: %v", err)
	}
	return db
}

func TestAllowedTables_BlocksOffListTable(t *testing.T) {
	setupAllowedTablesFixture(t)
	db := openScoped(t, []string{"orders"})
	defer db.Close()

	_, err := db.Query(context.Background(), "SELECT id, salary FROM secret_payroll")
	if err == nil {
		t.Fatal("querying a table outside allowed_tables must be rejected")
	}
	if !strings.Contains(err.Error(), "secret_payroll") {
		t.Errorf("error should name the offending table, got: %v", err)
	}
}

func TestAllowedTables_PermitsListedTable(t *testing.T) {
	setupAllowedTablesFixture(t)
	db := openScoped(t, []string{"orders"})
	defer db.Close()

	res, err := db.Query(context.Background(), "SELECT id, total FROM orders")
	if err != nil {
		t.Fatalf("querying an allowed table must succeed: %v", err)
	}
	if len(res.Rows) != 1 {
		t.Fatalf("expected 1 row from orders, got %d", len(res.Rows))
	}
}

func TestAllowedTables_JoinRequiresAllTablesAllowed(t *testing.T) {
	setupAllowedTablesFixture(t)
	db := openScoped(t, []string{"orders"})
	defer db.Close()

	_, err := db.Query(context.Background(),
		"SELECT o.id, p.salary FROM orders o JOIN secret_payroll p ON o.id = p.id")
	if err == nil {
		t.Fatal("a join pulling in a non-allowed table must be rejected")
	}
}

func TestAllowedTables_JoinOfTwoAllowedTablesSucceeds(t *testing.T) {
	setupAllowedTablesFixture(t)
	db := openScoped(t, []string{"orders", "secret_payroll"})
	defer db.Close()

	_, err := db.Query(context.Background(),
		"SELECT o.id, p.salary FROM orders o JOIN secret_payroll p ON o.id = p.id")
	if err != nil {
		t.Fatalf("a join of two allowed tables must succeed: %v", err)
	}
}

func TestAllowedTables_CTEAliasNeverNeedsAllowlisting(t *testing.T) {
	setupAllowedTablesFixture(t)
	db := openScoped(t, []string{"orders"})
	defer db.Close()

	_, err := db.Query(context.Background(),
		"WITH recent AS (SELECT * FROM orders) SELECT * FROM recent")
	if err != nil {
		t.Fatalf("a CTE built entirely from allowed tables must succeed: %v", err)
	}
}

func TestAllowedTables_CTEStillEnforcesRealTableInside(t *testing.T) {
	setupAllowedTablesFixture(t)
	db := openScoped(t, []string{"orders"})
	defer db.Close()

	_, err := db.Query(context.Background(),
		"WITH leak AS (SELECT * FROM secret_payroll) SELECT * FROM leak")
	if err == nil {
		t.Fatal("a CTE whose body queries a non-allowed table must still be rejected")
	}
}

func TestAllowedTables_SchemaQualifiedNameMatchesBareAllowlistEntry(t *testing.T) {
	setupAllowedTablesFixture(t)
	db := openScoped(t, []string{"orders"})
	defer db.Close()

	_, err := db.Query(context.Background(), "SELECT id FROM public.orders")
	if err != nil {
		t.Fatalf("schema-qualified reference to an allowed table must succeed: %v", err)
	}
}

func TestAllowedTables_CaseInsensitive(t *testing.T) {
	setupAllowedTablesFixture(t)
	db := openScoped(t, []string{"Orders"})
	defer db.Close()

	_, err := db.Query(context.Background(), "SELECT id FROM orders")
	if err != nil {
		t.Fatalf("allowed_tables must match case-insensitively: %v", err)
	}
}

func TestAllowedTables_QuotedIdentifierEnforced(t *testing.T) {
	setupAllowedTablesFixture(t)
	db := openScoped(t, []string{"orders"})
	defer db.Close()

	_, err := db.Query(context.Background(), `SELECT id FROM "My Table"`)
	if err == nil {
		t.Fatal("a double-quoted identifier for a non-allowed table must still be rejected")
	}
}

func TestAllowedTables_BareTableShorthandEnforced(t *testing.T) {
	setupAllowedTablesFixture(t)
	db := openScoped(t, []string{"orders"})
	defer db.Close()

	if _, err := db.Query(context.Background(), "TABLE secret_payroll"); err == nil {
		t.Fatal("Postgres's bare TABLE shorthand must not bypass allowed_tables")
	}
	res, err := db.Query(context.Background(), "TABLE orders")
	if err != nil {
		t.Fatalf("TABLE shorthand on an allowed table must succeed: %v", err)
	}
	if len(res.Rows) != 1 {
		t.Fatalf("expected 1 row from orders, got %d", len(res.Rows))
	}
}

func TestAllowedTables_OnlyModifierEnforcedOnRealTable(t *testing.T) {
	setupAllowedTablesFixture(t)
	db := openScoped(t, []string{"orders"})
	defer db.Close()

	if _, err := db.Query(context.Background(), "SELECT * FROM ONLY orders"); err != nil {
		t.Fatalf("FROM ONLY on an allowed table must succeed (ONLY must not be mistaken for the table name): %v", err)
	}
	if _, err := db.Query(context.Background(), "SELECT * FROM ONLY secret_payroll"); err == nil {
		t.Fatal("FROM ONLY must still enforce allowed_tables on the real table name")
	}
}

func TestAllowedTables_WithRecursiveAliasNeverNeedsAllowlisting(t *testing.T) {
	setupAllowedTablesFixture(t)
	db := openScoped(t, []string{"orders"})
	defer db.Close()

	_, err := db.Query(context.Background(),
		"WITH RECURSIVE cte_name AS (SELECT id FROM orders) SELECT * FROM cte_name")
	if err != nil {
		t.Fatalf("a WITH RECURSIVE CTE built entirely from allowed tables must succeed (RECURSIVE must not be mistaken for the CTE name): %v", err)
	}
	_, err = db.Query(context.Background(),
		"WITH RECURSIVE leak AS (SELECT id FROM secret_payroll) SELECT * FROM leak")
	if err == nil {
		t.Fatal("WITH RECURSIVE must still enforce allowed_tables on the real table inside the CTE body")
	}
}

func TestAllowedTables_SchemaHidesDisallowedTables(t *testing.T) {
	setupAllowedTablesFixture(t)
	db := openScoped(t, []string{"orders"})
	defer db.Close()

	cat, err := db.Schema(context.Background())
	if err != nil {
		t.Fatalf("schema: %v", err)
	}
	names := map[string]bool{}
	for _, tbl := range cat.Tables {
		names[tbl.Name] = true
	}
	if names["secret_payroll"] {
		t.Fatal("Schema() disclosed a table outside allowed_tables")
	}
	if !names["orders"] {
		t.Fatalf("Schema() must still list the allowed table, got %+v", names)
	}
}

func TestAllowedTables_SchemaSampleValuesNeverTouchDisallowedTables(t *testing.T) {
	setupAllowedTablesFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db, err := Open(ctx, ConnConfig{
		Kind: "postgres", DSN: allowedTablesTestDSN, SampleValues: true,
		Security: SecurityPolicy{Mode: "read_only", AllowedTables: []string{"orders"}},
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
		if tbl.Name == "secret_payroll" {
			t.Fatal("secret_payroll must not appear in Schema() output at all")
		}
	}
}

func TestAllowedTables_EmptyListMeansUnrestricted(t *testing.T) {
	setupAllowedTablesFixture(t)
	db := openScoped(t, nil)
	defer db.Close()

	_, err := db.Query(context.Background(), "SELECT id, salary FROM secret_payroll")
	if err != nil {
		t.Fatalf("an empty allowed_tables must mean unrestricted (matches every other policy field's convention): %v", err)
	}
}
