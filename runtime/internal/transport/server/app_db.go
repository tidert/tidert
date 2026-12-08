package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	_ "github.com/glebarez/go-sqlite"

	appdbmod "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/appdb"
)

const appDBFile = ".appdb/app.sqlite"

var appDBs sync.Map

func openAppDB(home string) (*sql.DB, error) {
	if home == "" {
		return nil, errors.New("this app has no folder to keep its database in")
	}
	path := filepath.Join(home, appDBFile)
	if v, ok := appDBs.Load(path); ok {
		return v.(*sql.DB), nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if v, loaded := appDBs.LoadOrStore(path, db); loaded {
		_ = db.Close()
		return v.(*sql.DB), nil
	}
	return db, nil
}

func returnsRows(stmt string) bool {
	s := strings.ToUpper(strings.TrimLeft(stmt, " \t\r\n("))
	for _, k := range []string{"SELECT", "WITH", "PRAGMA", "VALUES", "EXPLAIN"} {
		if strings.HasPrefix(s, k) {
			return true
		}
	}
	return strings.Contains(s, " RETURNING ")
}

func runOnAppDB(ctx context.Context, db *sql.DB, stmt string, params []any) (*appdbmod.SQLResult, error) {
	if returnsRows(stmt) {
		rows, err := db.QueryContext(ctx, stmt, params...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		cols, err := rows.Columns()
		if err != nil {
			return nil, err
		}
		out := []map[string]any{}
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				return nil, err
			}
			row := make(map[string]any, len(cols))
			for i, c := range cols {
				if b, ok := vals[i].([]byte); ok {
					row[c] = string(b)
				} else {
					row[c] = vals[i]
				}
			}
			out = append(out, row)
			if len(out) >= 10000 {
				break
			}
		}
		return &appdbmod.SQLResult{Rows: out}, rows.Err()
	}
	res, err := db.ExecContext(ctx, stmt, params...)
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	return &appdbmod.SQLResult{RowsWritten: n}, nil
}

func (d *Daemon) databaseHome(ctx context.Context, appID, sessionWD string) string {
	if d.appMgr == nil || appID == "" {
		return sessionWD
	}
	app, err := d.appMgr.Get(ctx, appID)
	if err != nil || app == nil || app.Meta == nil || app.BundleDir == "" || app.Meta.Origin != "studio" {
		return sessionWD
	}
	return app.BundleDir
}

func (d *Daemon) runAppSQL(ctx context.Context, appID, sessionID, userID, stmt string) (*appdbmod.SQLResult, error) {
	if userID != "" {
		ctx = withUserID(ctx, userID)
	}
	wd, err := d.sessionWorkdir(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	db, err := openAppDB(d.databaseHome(ctx, appID, wd))
	if err != nil {
		return nil, fmt.Errorf("app database: %w", err)
	}
	return runOnAppDB(ctx, db, stmt, nil)
}
