package db

import (
	"strings"
	"sync"
	"sync/atomic"

	"gorm.io/gorm"
)

var (
	tableVersions  sync.Map
	rowVersions    sync.Map
	untrackedWrite atomic.Uint64
)

// TableVersion moves on every write to table, on this node or another one.
func TableVersion(table string) uint64 {
	v, _ := tableVersions.LoadOrStore(table, new(atomic.Uint64))
	return v.(*atomic.Uint64).Load() + untrackedWrite.Load()
}

// RowsVersion moves when a row of table already there may have changed: an
// update, a delete or a write that cannot be told apart. An insert does not move
// it, so a cache of rows found (never of rows missing) stays valid when rows are added.
func RowsVersion(table string) uint64 {
	v, _ := rowVersions.LoadOrStore(table, new(atomic.Uint64))
	return v.(*atomic.Uint64).Load() + untrackedWrite.Load()
}

func bumpTable(table string) {
	bumpTableOp(table, false)
}

func bumpTableOp(table string, insert bool) {
	if table == "" {
		untrackedWrite.Add(1)
		return
	}
	v, _ := tableVersions.LoadOrStore(table, new(atomic.Uint64))
	v.(*atomic.Uint64).Add(1)
	if !insert {
		r, _ := rowVersions.LoadOrStore(table, new(atomic.Uint64))
		r.(*atomic.Uint64).Add(1)
	}
}

func bumpWritten(db *gorm.DB) {
	if db.Statement == nil {
		untrackedWrite.Add(1)
		return
	}
	bumpTable(db.Statement.Table)
}

// bumpCreated: an insert, unless it also updates rows on conflict.
func bumpCreated(db *gorm.DB) {
	if db.Statement == nil {
		untrackedWrite.Add(1)
		return
	}
	_, upsert := db.Statement.Clauses["ON CONFLICT"]
	bumpTableOp(db.Statement.Table, !upsert)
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

var trackedConfigs sync.Map // *gorm.Config whose writes move the versions

// TrackVersions counts the writes of a database opened without Open (a test's,
// a host's), so caches may trust its versions.
func TrackVersions(root *gorm.DB) error {
	return useTableVersions(root)
}

func useTableVersions(root *gorm.DB) error {
	if _, done := trackedConfigs.Load(root.Config); done {
		return nil
	}
	cb := root.Callback()
	if err := cb.Create().After("gorm:create").Register("versions:create", bumpCreated); err != nil {
		return err
	}
	if err := cb.Update().After("gorm:update").Register("versions:update", bumpWritten); err != nil {
		return err
	}
	if err := cb.Delete().After("gorm:delete").Register("versions:delete", bumpWritten); err != nil {
		return err
	}
	if err := cb.Raw().After("gorm:raw").Register("versions:raw", bumpRaw); err != nil {
		return err
	}
	trackedConfigs.Store(root.Config, true)
	return nil
}
