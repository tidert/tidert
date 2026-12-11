package server

import (
	"gorm.io/gorm"

	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/db"
)

// tableVersions gives the public API's lookups the database's table versions,
// so they answer from memory until a table changes on any node.
type tableVersions struct{}

func (tableVersions) Version(table string) uint64 { return db.TableVersion(table) }

func (tableVersions) Rows(table string) uint64 { return db.RowsVersion(table) }

func (tableVersions) Trusted(conn *gorm.DB) bool { return db.VersionsTrusted(conn) }
