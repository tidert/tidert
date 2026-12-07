//go:build !oracle

package db

import (
	"fmt"

	"gorm.io/gorm"
)

func oracleDialect(dsn string) (gorm.Dialector, error) {
	return nil, fmt.Errorf("db: oracle driver not built — rebuild with -tags oracle and install Oracle Instant Client")
}
