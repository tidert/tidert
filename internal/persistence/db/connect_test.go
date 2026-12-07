package db

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestOpen_SQLite_PingsSuccessfully(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "test.db")
	gdb, err := Open(Options{Driver: DriverSQLite, DSN: dsn, LogLevel: "silent"}, nil)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := gdb.DB()
	if err != nil {
		t.Fatalf("get sql.DB: %v", err)
	}
	if err := sqlDB.Ping(); err != nil {
		t.Fatalf("ping after open: %v", err)
	}
	_ = sqlDB.Close()
}

func TestOpen_SQLite_UsesWALAndBusyTimeout(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "test.db")
	gdb, err := Open(Options{Driver: DriverSQLite, DSN: dsn, LogLevel: "silent"}, nil)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := gdb.DB()
	if err != nil {
		t.Fatalf("get sql.DB: %v", err)
	}
	defer sqlDB.Close()

	var mode string
	if err := sqlDB.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil {
		t.Fatalf("query journal_mode: %v", err)
	}
	if mode != "wal" {
		t.Fatalf("journal_mode = %q, want wal", mode)
	}

	var timeout int
	if err := sqlDB.QueryRow("PRAGMA busy_timeout").Scan(&timeout); err != nil {
		t.Fatalf("query busy_timeout: %v", err)
	}
	if timeout != 5000 {
		t.Fatalf("busy_timeout = %d, want 5000", timeout)
	}
}

func TestSQLiteDSNWithPragmas_DoesNotDuplicateExisting(t *testing.T) {
	dsn := "/tmp/x.db?_pragma=journal_mode(DELETE)"
	got := SQLiteDSNWithPragmas(dsn)
	if strings.Count(got, "journal_mode") != 1 {
		t.Fatalf("expected caller-supplied journal_mode to be left alone, got %q", got)
	}
	if !strings.Contains(got, "busy_timeout") {
		t.Fatalf("expected busy_timeout to still be added, got %q", got)
	}
}

func TestOpen_UnknownDriver_Errors(t *testing.T) {
	if _, err := Open(Options{Driver: "nope", DSN: "x"}, nil); err == nil {
		t.Fatal("expected error for unknown driver")
	}
}

func TestOpen_UnreachablePostgres_FailsEagerly(t *testing.T) {
	dsn := "host=127.0.0.1 port=1 user=x password=y dbname=z sslmode=disable connect_timeout=2"
	if _, err := Open(Options{Driver: DriverPostgres, DSN: dsn, LogLevel: "silent"}, nil); err == nil {
		t.Fatal("expected eager ping failure for an unreachable postgres, got nil")
	}
}
