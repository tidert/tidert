package db

import (
	"io"
	"os"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

type logRow struct {
	ID   string `gorm:"primaryKey"`
	Name string
}

// captureStdout runs fn and returns what the query logger wrote.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	fn()
	os.Stdout = old
	w.Close()
	b, _ := io.ReadAll(r)
	return string(b)
}

func TestQueryLogger_ANotFoundIsNotAnErrorButARealErrorIs(t *testing.T) {
	out := captureStdout(t, func() {
		g, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: newGormLogger(nil, "warn")})
		if err != nil {
			t.Fatal(err)
		}
		if err := g.AutoMigrate(&logRow{}); err != nil {
			t.Fatal(err)
		}
		var row logRow
		_ = g.Where("id = ?", "absent").First(&row).Error
		_ = g.Raw("select * from no_such_table").Scan(&row).Error
	})
	if strings.Contains(out, "record not found") {
		t.Fatalf("a lookup that finds nothing is not journaled: %s", out)
	}
	if !strings.Contains(out, "no_such_table") {
		t.Fatalf("a real error is still journaled: %q", out)
	}
	if strings.Contains(out, "\x1b[") {
		t.Fatalf("no colour codes in the journal: %q", out)
	}
}
