package db

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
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
	step("raw write", func() error { return g.Exec("UPDATE other_rows SET id = id").Error }, rows, "")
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
