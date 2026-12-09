package db

import (
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type versionedRow struct {
	ID   string `gorm:"primaryKey"`
	Name string
}

type otherRow struct {
	ID string `gorm:"primaryKey"`
}

func TestTableVersion_MovesOnEveryWriteToThatTableOnly(t *testing.T) {
	g, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := useTableVersions(g); err != nil {
		t.Fatal(err)
	}
	if err := g.AutoMigrate(&versionedRow{}, &otherRow{}); err != nil {
		t.Fatal(err)
	}
	rows, others := "versioned_rows", "other_rows"
	step := func(what string, write func() error, moved, still string) {
		t.Helper()
		beforeMoved, beforeStill := TableVersion(moved), TableVersion(still)
		if err := write(); err != nil {
			t.Fatal(err)
		}
		if TableVersion(moved) == beforeMoved {
			t.Errorf("%s did not move %s", what, moved)
		}
		if still != "" && TableVersion(still) != beforeStill {
			t.Errorf("%s moved %s too", what, still)
		}
	}
	step("create", func() error { return g.Create(&versionedRow{ID: "a", Name: "x"}).Error }, rows, others)
	step("update", func() error { return g.Model(&versionedRow{ID: "a"}).Update("name", "y").Error }, rows, others)
	step("delete", func() error { return g.Delete(&versionedRow{ID: "a"}).Error }, rows, others)
	step("raw write", func() error { return g.Exec("UPDATE other_rows SET id = id").Error }, others, rows)
	before := TableVersion(rows)
	var n int64
	if err := g.Raw("SELECT count(*) FROM versioned_rows").Scan(&n).Error; err != nil {
		t.Fatal(err)
	}
	if err := g.Find(&[]versionedRow{}).Error; err != nil {
		t.Fatal(err)
	}
	if TableVersion(rows) != before {
		t.Error("a read moved the version")
	}
}

// A cache of rows found stays right when rows are added, so an insert moves the
// table's version but not the version of the rows already there.
func TestRowsVersion_MovesWhenARowThereMayHaveChangedNotOnAnInsert(t *testing.T) {
	g, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if VersionsTrusted(g) {
		t.Fatal("a database whose writes are not counted was trusted")
	}
	if err := TrackVersions(g); err != nil {
		t.Fatal(err)
	}
	if !VersionsTrusted(g) {
		t.Fatal("a counted sqlite database was not trusted")
	}
	if err := g.AutoMigrate(&versionedRow{}); err != nil {
		t.Fatal(err)
	}
	rows := "versioned_rows"
	step := func(what string, write func() error, rowsMove bool) {
		t.Helper()
		table, existing := TableVersion(rows), RowsVersion(rows)
		if err := write(); err != nil {
			t.Fatal(err)
		}
		if TableVersion(rows) == table {
			t.Errorf("%s did not move the table's version", what)
		}
		if moved := RowsVersion(rows) != existing; moved != rowsMove {
			t.Errorf("%s: rows version moved = %v, want %v", what, moved, rowsMove)
		}
	}
	step("insert", func() error { return g.Create(&versionedRow{ID: "a", Name: "x"}).Error }, false)
	step("upsert", func() error {
		return g.Clauses(clause.OnConflict{UpdateAll: true}).Create(&versionedRow{ID: "a", Name: "y"}).Error
	}, true)
	step("update", func() error { return g.Model(&versionedRow{ID: "a"}).Update("name", "z").Error }, true)
	step("delete", func() error { return g.Delete(&versionedRow{ID: "a"}).Error }, true)
	step("raw write", func() error { return g.Exec("DELETE FROM versioned_rows").Error }, true)

	feed := &changeFeed{filter: &absenceFilter{columns: map[string]map[string]*absenceColumn{}}}
	table, existing := TableVersion(rows), RowsVersion(rows)
	feed.apply(`{"t":"versioned_rows","o":"INSERT","v":{}}`)
	if TableVersion(rows) == table || RowsVersion(rows) != existing {
		t.Error("another node's insert: the table's version must move, the rows' must not")
	}
	for _, payload := range []string{`{"t":"versioned_rows","o":"UPDATE","v":{}}`, `{"t":"versioned_rows","v":{}}`} {
		existing = RowsVersion(rows)
		feed.apply(payload)
		if RowsVersion(rows) == existing {
			t.Errorf("another node's change %s did not move the rows' version", payload)
		}
	}
}

// A raw write moves the versions of the table it writes, not every table's: a
// background UPDATE of one table must not empty the caches of the others.
func TestRawWrites_MoveOnlyTheirTable(t *testing.T) {
	for sql, want := range map[string]struct {
		table  string
		insert bool
		ok     bool
	}{
		"INSERT INTO public_usage (a) VALUES (1)":                          {"public_usage", true, true},
		"INSERT INTO `public_usage` (a) VALUES (1) ON CONFLICT DO NOTHING": {"public_usage", false, true},
		`UPDATE "sessions" SET a = 1 WHERE id = 2`:                         {"sessions", false, true},
		"UPDATE public.sessions SET a = 1":                                 {"sessions", false, true},
		"DELETE FROM ONLY jobs WHERE id = 1":                               {"jobs", false, true},
		"UPDATE a SET x = 1; DELETE FROM b":                                {"", false, false},
		"CREATE TABLE x (a int)":                                           {"", false, false},
	} {
		table, insert, ok := rawTarget(strings.ToUpper(sql))
		if ok != want.ok || ok && (table != want.table || insert != want.insert) {
			t.Errorf("%s: got %q insert=%v ok=%v, want %+v", sql, table, insert, ok, want)
		}
	}
	g, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := TrackVersions(g); err != nil {
		t.Fatal(err)
	}
	if err := g.AutoMigrate(&versionedRow{}, &otherRow{}); err != nil {
		t.Fatal(err)
	}
	before, beforeOther := RowsVersion("versioned_rows"), RowsVersion("other_rows")
	if err := g.Exec("UPDATE versioned_rows SET name = 'x'").Error; err != nil {
		t.Fatal(err)
	}
	if RowsVersion("versioned_rows") == before {
		t.Error("a raw update did not move its table")
	}
	if RowsVersion("other_rows") != beforeOther {
		t.Error("a raw update of one table moved another table")
	}
}

// A change feed that stops moves every version once; its failed reconnections
// do not move them again.
func TestChangeFeedStop_MovesEveryVersionOnce(t *testing.T) {
	f := &absenceFilter{columns: map[string]map[string]*absenceColumn{}}
	f.armed.Store(true)
	before := RowsVersion("any_table")
	f.forget()
	if RowsVersion("any_table") == before {
		t.Fatal("a stopped feed did not move the versions")
	}
	stopped := RowsVersion("any_table")
	for range 3 {
		f.forget()
	}
	if RowsVersion("any_table") != stopped {
		t.Fatal("failed reconnections moved the versions again")
	}
}
