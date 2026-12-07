package db

import (
	"fmt"
	"reflect"
	"strings"
	"sync"

	"gorm.io/gorm"
)

// knownTables is a dialect that remembers which tables exist: the question is
// asked on hot paths, and a table that exists stays until it is dropped here.
type knownTables struct {
	gorm.Dialector
	seen *sync.Map
}

func (k knownTables) Migrator(db *gorm.DB) gorm.Migrator {
	return tableMigrator{Migrator: k.Dialector.Migrator(db), seen: k.seen}
}

func (k knownTables) SavePoint(tx *gorm.DB, name string) error {
	if d, ok := k.Dialector.(gorm.SavePointerDialectorInterface); ok {
		return d.SavePoint(tx, name)
	}
	return gorm.ErrUnsupportedDriver
}

func (k knownTables) RollbackTo(tx *gorm.DB, name string) error {
	if d, ok := k.Dialector.(gorm.SavePointerDialectorInterface); ok {
		return d.RollbackTo(tx, name)
	}
	return gorm.ErrUnsupportedDriver
}

func (k knownTables) Translate(err error) error {
	if d, ok := k.Dialector.(gorm.ErrorTranslator); ok {
		return d.Translate(err)
	}
	return err
}

type tableMigrator struct {
	gorm.Migrator
	seen *sync.Map
}

func (m tableMigrator) HasTable(value any) bool {
	key := tableKey(value)
	if v, known := m.seen.Load(key); known {
		return v.(bool)
	}
	exists := m.Migrator.HasTable(value)
	m.seen.Store(key, exists)
	return exists
}

func (m tableMigrator) CreateTable(values ...any) error {
	defer m.seen.Clear()
	return m.Migrator.CreateTable(values...)
}

func (m tableMigrator) AutoMigrate(values ...any) error {
	defer m.seen.Clear()
	return m.Migrator.AutoMigrate(values...)
}

func (m tableMigrator) DropTable(values ...any) error {
	m.seen.Clear()
	return m.Migrator.DropTable(values...)
}

func (m tableMigrator) RenameTable(from, to any) error {
	m.seen.Clear()
	return m.Migrator.RenameTable(from, to)
}

func forgetTables(tx *gorm.DB, seen *sync.Map) {
	sql := strings.ToLower(tx.Statement.SQL.String())
	if strings.Contains(sql, "create") || strings.Contains(sql, "drop") || strings.Contains(sql, "alter") || strings.Contains(sql, "rename") {
		seen.Clear()
	}
}

func tableKey(value any) string {
	if name, ok := value.(string); ok {
		return "table:" + name
	}
	t := reflect.TypeOf(value)
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == nil || t.Name() == "" {
		return fmt.Sprintf("value:%#v", value)
	}
	return "type:" + t.PkgPath() + "." + t.Name()
}
