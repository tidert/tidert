package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"

	_ "github.com/glebarez/go-sqlite"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/rs/zerolog/log"
)

type liteDB struct {
	db *sql.DB
}

type liteExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func isSQLiteDSN(dsn string) bool {
	d := strings.ToLower(dsn)
	return strings.HasPrefix(d, "sqlite:") || strings.HasPrefix(d, "file:") ||
		strings.HasSuffix(d, ".db") || strings.HasSuffix(d, ".sqlite") || strings.HasSuffix(d, ".sqlite3")
}

func sqlitePath(dsn string) string {
	path := strings.TrimPrefix(strings.TrimPrefix(dsn, "sqlite://"), "sqlite:")
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	for _, opt := range []string{"_pragma=journal_mode(WAL)", "_pragma=busy_timeout(10000)", "_pragma=foreign_keys(1)", "_pragma=synchronous(NORMAL)", "_txlock=immediate"} {
		key := opt
		if i := strings.Index(opt, "("); i >= 0 {
			key = opt[:i+1]
		} else if i := strings.Index(opt, "="); i >= 0 {
			key = opt[:i+1]
		}
		if strings.Contains(path, key) {
			continue
		}
		path += sep + opt
		sep = "&"
	}
	return path
}

func openSQLite(ctx context.Context, dsn string) (*Pool, error) {
	path := sqlitePath(dsn)
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("db: open sqlite: %w", err)
	}
	if strings.Contains(path, ":memory:") || strings.Contains(path, "mode=memory") {
		conn.SetMaxOpenConns(1)
	} else {
		conn.SetMaxOpenConns(16)
	}
	if err := conn.PingContext(ctx); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("db: sqlite ping failed: %w", err)
	}
	log.Info().Str("dialect", "sqlite").Msg("db pool ready")
	return &Pool{lite: &liteDB{db: conn}}, nil
}

func (l *liteDB) Exec(ctx context.Context, query string, args ...any) (pgconn.CommandTag, error) {
	return liteExec(ctx, l.db, query, args)
}

func (l *liteDB) Query(ctx context.Context, query string, args ...any) (pgx.Rows, error) {
	return liteQuery(ctx, l.db, query, args)
}

func (l *liteDB) QueryRow(ctx context.Context, query string, args ...any) pgx.Row {
	rows, err := liteQuery(ctx, l.db, query, args)
	return &liteRow{rows: rows, err: err}
}

func (l *liteDB) Begin(ctx context.Context) (pgx.Tx, error) {
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	return &liteTx{tx: tx}, nil
}

func liteExec(ctx context.Context, x liteExecer, query string, args []any) (pgconn.CommandTag, error) {
	q, a, err := toSQLite(query, args)
	if err != nil {
		return pgconn.CommandTag{}, err
	}
	if q == "" {
		return pgconn.NewCommandTag("SELECT 0"), nil
	}
	res, err := x.ExecContext(ctx, q, a...)
	if err != nil {
		return pgconn.CommandTag{}, liteError(err, q)
	}
	n, _ := res.RowsAffected()
	verb := strings.ToUpper(firstWord(q))
	if verb == "INSERT" {
		return pgconn.NewCommandTag(fmt.Sprintf("INSERT 0 %d", n)), nil
	}
	return pgconn.NewCommandTag(fmt.Sprintf("%s %d", verb, n)), nil
}

func liteQuery(ctx context.Context, x liteExecer, query string, args []any) (pgx.Rows, error) {
	q, a, err := toSQLite(query, args)
	if err != nil {
		return nil, err
	}
	if q == "" {
		q = "SELECT 1 WHERE 0"
	}
	rows, err := x.QueryContext(ctx, q, a...)
	if err != nil {
		return nil, liteError(err, q)
	}
	cols, err := rows.Columns()
	if err != nil {
		_ = rows.Close()
		return nil, err
	}
	return &liteRows{rows: rows, cols: cols}, nil
}

func liteError(err error, q string) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return fmt.Errorf("%w [sqlite: %s]", err, oneLine(q))
}

func oneLine(q string) string {
	q = strings.Join(strings.Fields(q), " ")
	if len(q) > 300 {
		q = q[:300] + "…"
	}
	return q
}

func firstWord(q string) string {
	q = strings.TrimSpace(q)
	for strings.HasPrefix(q, "(") {
		q = strings.TrimSpace(q[1:])
	}
	if i := strings.IndexAny(q, " \t\n("); i > 0 {
		return q[:i]
	}
	return q
}

type liteRows struct {
	rows    *sql.Rows
	cols    []string
	err     error
	closed  bool
	current []any
}

func (r *liteRows) Close() {
	if !r.closed {
		r.closed = true
		_ = r.rows.Close()
	}
}

func (r *liteRows) Err() error {
	if r.err != nil {
		return r.err
	}
	return r.rows.Err()
}

func (r *liteRows) CommandTag() pgconn.CommandTag { return pgconn.NewCommandTag("SELECT") }

func (r *liteRows) FieldDescriptions() []pgconn.FieldDescription {
	out := make([]pgconn.FieldDescription, len(r.cols))
	for i, c := range r.cols {
		out[i] = pgconn.FieldDescription{Name: c}
	}
	return out
}

func (r *liteRows) Next() bool {
	if r.closed {
		return false
	}
	if !r.rows.Next() {
		r.Close()
		return false
	}
	holders := make([]any, len(r.cols))
	ptrs := make([]any, len(r.cols))
	for i := range holders {
		ptrs[i] = &holders[i]
	}
	if err := r.rows.Scan(ptrs...); err != nil {
		r.err = err
		r.Close()
		return false
	}
	r.current = holders
	return true
}

func (r *liteRows) Scan(dest ...any) error {
	if r.current == nil {
		return errors.New("sqlite: Scan called without a row")
	}
	if len(dest) != len(r.current) {
		return fmt.Errorf("sqlite: %d destinations for %d columns", len(dest), len(r.current))
	}
	for i, d := range dest {
		if err := assign(d, r.current[i]); err != nil {
			return fmt.Errorf("sqlite: column %q: %w", r.cols[i], err)
		}
	}
	return nil
}

func (r *liteRows) Values() ([]any, error) {
	out := make([]any, len(r.current))
	copy(out, r.current)
	return out, nil
}

func (r *liteRows) RawValues() [][]byte { return nil }

func (r *liteRows) Conn() *pgx.Conn { return nil }

type liteRow struct {
	rows pgx.Rows
	err  error
}

func (r *liteRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	defer r.rows.Close()
	if !r.rows.Next() {
		if err := r.rows.Err(); err != nil {
			return err
		}
		return pgx.ErrNoRows
	}
	return r.rows.Scan(dest...)
}

type liteTx struct {
	tx   *sql.Tx
	mu   sync.Mutex
	done bool
}

func (t *liteTx) Begin(ctx context.Context) (pgx.Tx, error) {
	return nil, errors.New("sqlite: nested transactions are not supported")
}

func (t *liteTx) Commit(ctx context.Context) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done {
		return pgx.ErrTxClosed
	}
	t.done = true
	return t.tx.Commit()
}

func (t *liteTx) Rollback(ctx context.Context) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done {
		return pgx.ErrTxClosed
	}
	t.done = true
	return t.tx.Rollback()
}

func (t *liteTx) CopyFrom(ctx context.Context, tableName pgx.Identifier, columnNames []string, rowSrc pgx.CopyFromSource) (int64, error) {
	return 0, errors.New("sqlite: COPY is not supported")
}

func (t *liteTx) SendBatch(ctx context.Context, b *pgx.Batch) pgx.BatchResults {
	return nil
}

func (t *liteTx) LargeObjects() pgx.LargeObjects { return pgx.LargeObjects{} }

func (t *liteTx) Prepare(ctx context.Context, name, sql string) (*pgconn.StatementDescription, error) {
	return nil, errors.New("sqlite: prepared statements are not supported")
}

func (t *liteTx) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	return liteExec(ctx, t.tx, sql, args)
}

func (t *liteTx) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	return liteQuery(ctx, t.tx, sql, args)
}

func (t *liteTx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	rows, err := liteQuery(ctx, t.tx, sql, args)
	return &liteRow{rows: rows, err: err}
}

func (t *liteTx) Conn() *pgx.Conn { return nil }
