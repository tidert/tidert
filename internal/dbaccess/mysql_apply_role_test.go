package dbaccess

import (
	"context"
	"sync"
	"testing"
	"time"
)

func mysqlRootDSN() string {
	return envOr("DBACCESS_MYSQL_ROOT_DSN", "mysql://root:root@localhost:3307/ragtest")
}

func mysqlAppUserDSN() string {
	return envOr("DBACCESS_MYSQL_APPUSER_DSN", "mysql://dbaccess_app_user:apppass@localhost:3307/ragtest")
}

func setupMySQLApplyRoleFixture(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db, err := Open(ctx, ConnConfig{Kind: "mysql", DSN: mysqlRootDSN(), Security: SecurityPolicy{Mode: "read_write"}})
	if err != nil {
		t.Skip("mysql unreachable:", err)
	}
	defer db.Close()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS mysql_apply_role_secret`,
		`DROP TABLE IF EXISTS dbaccess_visible`,
		`DROP USER IF EXISTS 'dbaccess_app_user'@'%'`,
		`DROP ROLE IF EXISTS dbaccess_admin_role, dbaccess_restricted_role`,
		`CREATE TABLE mysql_apply_role_secret(id int, ssn text)`,
		`INSERT INTO mysql_apply_role_secret VALUES (1, '555-00-1111')`,
		`CREATE TABLE dbaccess_visible(id int)`,
		`CREATE ROLE dbaccess_admin_role`,
		`CREATE ROLE dbaccess_restricted_role`,
		`GRANT ALL PRIVILEGES ON *.* TO dbaccess_admin_role`,
		`GRANT SELECT ON dbaccess_visible TO dbaccess_restricted_role`,
		`CREATE USER 'dbaccess_app_user'@'%' IDENTIFIED BY 'apppass'`,
		`GRANT dbaccess_admin_role, dbaccess_restricted_role TO 'dbaccess_app_user'@'%'`,
		`SET DEFAULT ROLE dbaccess_admin_role TO 'dbaccess_app_user'@'%'`,
	} {
		if _, err := db.Query(ctx, stmt); err != nil {
			t.Fatalf("fixture setup %q: %v", stmt, err)
		}
	}
	if _, err := db.Query(ctx, "FLUSH PRIVILEGES"); err != nil {
		t.Fatalf("flush privileges: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cl, err := Open(ctx, ConnConfig{Kind: "mysql", DSN: mysqlRootDSN(), Security: SecurityPolicy{Mode: "read_write"}})
		if err != nil {
			return
		}
		defer cl.Close()
		_, _ = cl.Query(ctx, `DROP TABLE IF EXISTS mysql_apply_role_secret`)
		_, _ = cl.Query(ctx, `DROP TABLE IF EXISTS dbaccess_visible`)
		_, _ = cl.Query(ctx, `DROP USER IF EXISTS 'dbaccess_app_user'@'%'`)
		_, _ = cl.Query(ctx, `DROP ROLE IF EXISTS dbaccess_admin_role, dbaccess_restricted_role`)
	})
}

// TestMySQLApplyRole_ConcurrentQueriesNeverKeepDefaultRole guards a MySQL
// variant of the same escape fixed for Postgres: MySQL has no per-transaction
// role scoping (no SET LOCAL ROLE), so SET ROLE at Open time only ever
// activates for the one connection that ran it - every other connection the
// pool opens under concurrent load keeps the session's default role, which
// can be far more privileged than apply_role intends. Fixed by pinning the
// pool to a single connection whenever apply_role is set for MySQL.
func TestMySQLApplyRole_ConcurrentQueriesNeverKeepDefaultRole(t *testing.T) {
	setupMySQLApplyRoleFixture(t)
	ctx := context.Background()
	db, err := Open(ctx, ConnConfig{
		Kind: "mysql", DSN: mysqlAppUserDSN(),
		Security: SecurityPolicy{Mode: "read_only", ApplyRole: "dbaccess_restricted_role"},
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()

	const n = 20
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = db.Query(ctx, "SELECT ssn FROM mysql_apply_role_secret")
		}(i)
	}
	wg.Wait()

	for i, e := range errs {
		if e == nil {
			t.Fatalf("query %d succeeded: apply_role escaped to the default (more privileged) role under concurrent load", i)
		}
	}
}
