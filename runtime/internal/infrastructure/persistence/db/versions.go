package db

import (
	"strings"
	"sync"
	"sync/atomic"

	"gorm.io/gorm"
)

var (
	tableVersions  sync.Map
	untrackedWrite atomic.Uint64
)

func TableVersion(table string) uint64 {
	v, _ := tableVersions.LoadOrStore(table, new(atomic.Uint64))
	return v.(*atomic.Uint64).Load() + untrackedWrite.Load()
}

func bumpTable(table string) {
	if table == "" {
		untrackedWrite.Add(1)
		return
	}
	v, _ := tableVersions.LoadOrStore(table, new(atomic.Uint64))
	v.(*atomic.Uint64).Add(1)
}

func bumpWritten(db *gorm.DB) {
	if db.Statement == nil {
		untrackedWrite.Add(1)
		return
	}
	bumpTable(db.Statement.Table)
}

func bumpRaw(db *gorm.DB) {
	if db.Statement == nil {
		untrackedWrite.Add(1)
		return
	}
	sql := strings.ToUpper(strings.TrimSpace(db.Statement.SQL.String()))
	if strings.HasPrefix(sql, "SELECT") || strings.HasPrefix(sql, "PRAGMA") || strings.HasPrefix(sql, "WITH") && !strings.Contains(sql, "INSERT") && !strings.Contains(sql, "UPDATE") && !strings.Contains(sql, "DELETE") {
		return
	}
	untrackedWrite.Add(1)
}

func useTableVersions(root *gorm.DB) error {
	cb := root.Callback()
	if err := cb.Create().After("gorm:create").Register("versions:create", bumpWritten); err != nil {
		return err
	}
	if err := cb.Update().After("gorm:update").Register("versions:update", bumpWritten); err != nil {
		return err
	}
	if err := cb.Delete().After("gorm:delete").Register("versions:delete", bumpWritten); err != nil {
		return err
	}
	return cb.Raw().After("gorm:raw").Register("versions:raw", bumpRaw)
}
