package dbaccess

import "testing"

func TestGuardStatement_ReadOnly(t *testing.T) {
	ro := SecurityPolicy{Mode: "read_only"}
	allow := []string{
		"SELECT * FROM t",
		"select id from t where name='delete me'",
		"WITH x AS (SELECT 1) SELECT * FROM x",
		"SELECT 1 -- ; DROP TABLE t",
		"SELECT 1 /* DROP TABLE t */ FROM t",
		"SHOW TABLES",
		"EXPLAIN SELECT * FROM t",
	}
	for _, q := range allow {
		if err := guardStatement(q, ro); err != nil {
			t.Errorf("should ALLOW %q: %v", q, err)
		}
	}
	deny := []string{
		"DELETE FROM t",
		"UPDATE t SET a=1",
		"INSERT INTO t VALUES (1)",
		"DROP TABLE t",
		"TRUNCATE t",
		"SELECT 1; DROP TABLE t",
		"SELECT * FROM t; DELETE FROM t",
		"WITH x AS (DELETE FROM t RETURNING id) SELECT * FROM x",
		"GRANT ALL ON t TO bob",
	}
	for _, q := range deny {
		if err := guardStatement(q, ro); err == nil {
			t.Errorf("should DENY %q", q)
		}
	}
}

func TestGuardStatement_ReadWriteWithDenied(t *testing.T) {
	pol := SecurityPolicy{Mode: "read_write", DeniedStatements: []string{"drop", "truncate", "delete"}}
	if err := guardStatement("INSERT INTO t VALUES (1)", pol); err != nil {
		t.Errorf("read_write should allow INSERT: %v", err)
	}
	if err := guardStatement("UPDATE t SET a=1", pol); err != nil {
		t.Errorf("read_write should allow UPDATE: %v", err)
	}
	for _, q := range []string{"DROP TABLE t", "TRUNCATE t", "DELETE FROM t"} {
		if err := guardStatement(q, pol); err == nil {
			t.Errorf("denied_statements should block %q", q)
		}
	}
}

func TestHostFromDSN(t *testing.T) {
	cases := map[string]string{
		"postgres://u:p@db.example.com:5432/x":   "db.example.com",
		"mongodb://u:p@10.0.0.5:27017/x":         "10.0.0.5",
		"root:root@tcp(mysql.internal:3306)/rag": "mysql.internal",
	}
	for dsn, want := range cases {
		kind := "postgres"
		if want == "mysql.internal" {
			kind = "mysql"
		}
		if got := hostFromDSN(kind, dsn); got != want {
			t.Errorf("hostFromDSN(%q) = %q, want %q", dsn, got, want)
		}
	}
}

func TestHostFromDSN_PostgresKeywordForm(t *testing.T) {
	cases := map[string]string{
		"host=169.254.169.254 user=x password=y dbname=z": "169.254.169.254",
		"user=x host=db.internal port=5432 dbname=z":      "db.internal",
		"host='my host' user=x dbname=z":                  "my host",
		"hostaddr=127.0.0.1 user=x dbname=z":              "127.0.0.1",
		"user=x dbname=z":                                 "",
	}
	for dsn, want := range cases {
		if got := hostFromDSN("postgres", dsn); got != want {
			t.Errorf("hostFromDSN(%q) = %q, want %q", dsn, got, want)
		}
	}
}

func TestGuardEgress_BlocksPostgresKeywordFormMetadataHost(t *testing.T) {
	err := guardEgress("postgres", "host=169.254.169.254 user=x dbname=y", SecurityPolicy{Egress: "guarded"})
	if err == nil {
		t.Fatal("a keyword-form DSN pointing at a link-local/metadata host must be blocked, same as the URL form")
	}
}
