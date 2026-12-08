package db

import (
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func freshPostgres(t *testing.T) string {
	t.Helper()
	admin := os.Getenv("FLUXRT_TEST_PG_DSN")
	if admin == "" {
		t.Skip("FLUXRT_TEST_PG_DSN is not set")
	}
	conn, err := sql.Open("pgx", admin)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	name := fmt.Sprintf("changes_%d", time.Now().UnixNano())
	if _, err := conn.Exec("CREATE DATABASE " + name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if c, err := sql.Open("pgx", admin); err == nil {
			_, _ = c.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)")
			c.Close()
		}
	})
	u, err := url.Parse(admin)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	return u.String()
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("not within 2s: %s", what)
}

func TestChangeFeed_ANodeSeesAnotherNodesWriteWithoutQuerying(t *testing.T) {
	dsn := freshPostgres(t)
	a, err := Open(Options{Driver: DriverPostgres, DSN: dsn, LogLevel: "silent"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Exec("CREATE TABLE session_identities (id serial primary key, session_id text)").Error; err != nil {
		t.Fatal(err)
	}
	b, err := Open(Options{Driver: DriverPostgres, DSN: dsn, LogLevel: "silent"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	TrustAbsence(a)
	TrustAbsence(b)
	if !VersionsTrusted(b) {
		t.Fatal("b listens to the database's changes once trusted")
	}
	if !Absent(b, "session_identities", "session_id", "s-1") {
		t.Fatal("an empty table proves the session has no identity")
	}
	before := TableVersion("session_identities")
	if err := a.Exec("INSERT INTO session_identities (session_id) VALUES ('s-1')").Error; err != nil {
		t.Fatal(err)
	}
	eventually(t, "b learns about a's insert", func() bool { return !Absent(b, "session_identities", "session_id", "s-1") })
	eventually(t, "the table version moves on b", func() bool { return TableVersion("session_identities") > before })
	if !Absent(b, "session_identities", "session_id", "s-2") {
		t.Fatal("other sessions stay known absent")
	}

	if err := a.Exec("SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE query LIKE 'LISTEN%' AND datname = current_database()").Error; err != nil {
		t.Fatal(err)
	}
	eventually(t, "a lost feed stops trusting absence", func() bool { return !VersionsTrusted(b) })
	if err := a.Exec("INSERT INTO session_identities (session_id) VALUES ('s-2')").Error; err != nil {
		t.Fatal(err)
	}
	if Absent(b, "session_identities", "session_id", "s-2") {
		t.Fatal("while the feed is down, a node never claims absence")
	}
	eventually(t, "the feed comes back", func() bool { return VersionsTrusted(b) })
	if Absent(b, "session_identities", "session_id", "s-2") {
		t.Fatal("after the feed comes back, a write made while it was down is known")
	}
	if !Absent(b, "session_identities", "session_id", "s-3") {
		t.Fatal("after the feed comes back, absence is trusted again")
	}
}

func TestChangeFeed_ATableCreatedLaterIsNeverTrusted(t *testing.T) {
	dsn := freshPostgres(t)
	a, err := Open(Options{Driver: DriverPostgres, DSN: dsn, LogLevel: "silent"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	TrustAbsence(a)
	if err := a.Exec("CREATE TABLE message_quotes (id serial primary key, session_id text)").Error; err != nil {
		t.Fatal(err)
	}
	if Absent(a, "message_quotes", "session_id", "s-1") {
		t.Fatal("a table with no change trigger is read from the database")
	}
}
