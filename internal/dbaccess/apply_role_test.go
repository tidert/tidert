package dbaccess

import (
	"context"
	"sync"
	"testing"
	"time"
)

const applyRoleTestDSN = "postgres://postgres:postgres@127.0.0.1:5433/postgres?sslmode=disable"

func setupApplyRoleFixture(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db, err := Open(ctx, ConnConfig{Kind: "postgres", DSN: applyRoleTestDSN, Security: SecurityPolicy{Mode: "read_write"}})
	if err != nil {
		t.Skip("pg unreachable:", err)
	}
	defer db.Close()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS apply_role_rls_secrets`,
		`DROP TABLE IF EXISTS apply_role_no_grant`,
		`DROP ROLE IF EXISTS dbaccess_restricted_role`,
		`CREATE ROLE dbaccess_restricted_role NOLOGIN`,
		`CREATE TABLE apply_role_rls_secrets(id int, status text)`,
		`INSERT INTO apply_role_rls_secrets VALUES (1, 'TOP-SECRET-ROW')`,
		`ALTER TABLE apply_role_rls_secrets ENABLE ROW LEVEL SECURITY`,
		`GRANT SELECT ON apply_role_rls_secrets TO dbaccess_restricted_role`,
		`CREATE POLICY none_visible ON apply_role_rls_secrets FOR SELECT TO dbaccess_restricted_role USING (false)`,
		`CREATE TABLE apply_role_no_grant(id int, ssn text)`,
		`INSERT INTO apply_role_no_grant VALUES (1, '555-00-1111')`,
		`REVOKE ALL ON apply_role_no_grant FROM PUBLIC`,
	} {
		if _, err := db.Query(ctx, stmt); err != nil {
			t.Fatalf("fixture setup %q: %v", stmt, err)
		}
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cl, err := Open(ctx, ConnConfig{Kind: "postgres", DSN: applyRoleTestDSN, Security: SecurityPolicy{Mode: "read_write"}})
		if err != nil {
			return
		}
		defer cl.Close()
		_, _ = cl.Query(ctx, `DROP TABLE IF EXISTS apply_role_rls_secrets`)
		_, _ = cl.Query(ctx, `DROP TABLE IF EXISTS apply_role_no_grant`)
		_, _ = cl.Query(ctx, `DROP ROLE IF EXISTS dbaccess_restricted_role`)
	})
}

// TestApplyRole_ConcurrentQueriesNeverEscapeToOriginalUser guards a real
// privilege escalation: applySession's SET ROLE (at Open time) only lands on
// the one physical connection that happened to run it. Under any concurrent
// load, database/sql's pool opens more connections that never saw that SET
// and still run as the original DSN user - silently defeating apply_role,
// a hard security boundary (e.g. row-level security tied to that role).
func TestApplyRole_ConcurrentQueriesNeverEscapeToOriginalUser(t *testing.T) {
	setupApplyRoleFixture(t)
	ctx := context.Background()
	db, err := Open(ctx, ConnConfig{
		Kind: "postgres", DSN: applyRoleTestDSN,
		Security: SecurityPolicy{Mode: "read_only", ApplyRole: "dbaccess_restricted_role"},
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()

	const n = 20
	var wg sync.WaitGroup
	users := make([]string, n)
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			res, err := db.Query(ctx, "SELECT current_user")
			if err != nil {
				errs[i] = err
				return
			}
			users[i] = res.Rows[0]["current_user"].(string)
		}(i)
	}
	wg.Wait()

	for i := 0; i < n; i++ {
		if errs[i] != nil {
			t.Fatalf("query %d: %v", i, errs[i])
		}
		if users[i] != "dbaccess_restricted_role" {
			t.Fatalf("query %d ran as %q, want dbaccess_restricted_role - apply_role escaped under concurrent load", i, users[i])
		}
	}
}

// TestApplyRole_SampleValuesRunUnderTheRoleToo guards the same escape for
// Schema()'s sample_values path: sampleColumns reads real row data (SELECT
// DISTINCT col FROM table) and used to run it straight on s.db, never under
// the role, silently bypassing row-level security scoped to that role. A
// deny-all RLS policy on dbaccess_restricted_role makes this deterministic:
// if the sample query is genuinely running as that role, it must come back
// empty; if it silently ran as the original superuser (which bypasses RLS
// entirely), the real row would leak through.
func TestApplyRole_SampleValuesRunUnderTheRoleToo(t *testing.T) {
	setupApplyRoleFixture(t)
	ctx := context.Background()
	db, err := Open(ctx, ConnConfig{
		Kind: "postgres", DSN: applyRoleTestDSN, SampleValues: true,
		Security: SecurityPolicy{Mode: "read_only", ApplyRole: "dbaccess_restricted_role"},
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
		if tbl.Name != "apply_role_rls_secrets" {
			continue
		}
		for _, c := range tbl.Columns {
			for _, s := range c.Samples {
				if s == "TOP-SECRET-ROW" {
					t.Fatal("sample_values read a row-level-security-protected row: it ran as the wrong role")
				}
			}
		}
	}
}

// TestApplyRole_IntrospectionHidesTablesWithoutGrant guards a related leak:
// pg_class (used to list tables) shows every table's existence to every role
// regardless of GRANTs - unlike Query(), introspection didn't run under
// apply_role's role at all, and even once it does, pg_class alone still
// doesn't filter by privilege (verified against a real Postgres: a role
// with zero grants on a table still saw it via a role-scoped pg_class
// query). Fixed by adding an explicit has_table_privilege(...) filter.
func TestApplyRole_IntrospectionHidesTablesWithoutGrant(t *testing.T) {
	setupApplyRoleFixture(t)
	ctx := context.Background()
	db, err := Open(ctx, ConnConfig{
		Kind: "postgres", DSN: applyRoleTestDSN,
		Security: SecurityPolicy{Mode: "read_only", ApplyRole: "dbaccess_restricted_role"},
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
		if tbl.Name == "apply_role_no_grant" {
			t.Fatal("Schema() listed a table the apply_role role has no GRANT on")
		}
	}
}
