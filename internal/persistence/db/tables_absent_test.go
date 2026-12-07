package db

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm/logger"
)

type missingTable struct {
	ID string `gorm:"primaryKey"`
}

type countingLogger struct {
	logger.Interface
	mu  sync.Mutex
	sql []string
}

func (c *countingLogger) LogMode(logger.LogLevel) logger.Interface { return c }

func (c *countingLogger) Trace(_ context.Context, _ time.Time, fc func() (string, int64), _ error) {
	s, _ := fc()
	c.mu.Lock()
	c.sql = append(c.sql, s)
	c.mu.Unlock()
}

func (c *countingLogger) count(part string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, s := range c.sql {
		if strings.Contains(s, part) {
			n++
		}
	}
	return n
}

func TestHasTable_AMissingTableIsAskedOnceUntilATableIsCreated(t *testing.T) {
	g, err := Open(Options{Driver: DriverSQLite, DSN: filepath.Join(t.TempDir(), "d.db")}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	rec := &countingLogger{Interface: logger.Discard}
	g.Config.Logger = rec
	for i := 0; i < 20; i++ {
		if g.Migrator().HasTable(&missingTable{}) {
			t.Fatal("the table does not exist")
		}
	}
	if n := rec.count("sqlite_master"); n > 1 {
		t.Fatalf("a missing table was asked %d times", n)
	}
	if err := g.AutoMigrate(&missingTable{}); err != nil {
		t.Fatal(err)
	}
	if !g.Migrator().HasTable(&missingTable{}) {
		t.Fatal("a table created by a migration is seen at once")
	}
}
