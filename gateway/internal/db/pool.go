package db

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog/log"
)

type Dialect int

const (
	Postgres Dialect = iota
	SQLite
)

type Pool struct {
	pg          *pgxpool.Pool
	lite        *liteDB
	SharedUsers bool
}

func (p *Pool) Dialect() Dialect {
	if p.lite != nil {
		return SQLite
	}
	return Postgres
}

func (p *Pool) Postgres() *pgxpool.Pool { return p.pg }

func (p *Pool) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if p.lite != nil {
		return p.lite.Exec(ctx, sql, args...)
	}
	return p.pg.Exec(ctx, sql, args...)
}

func (p *Pool) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	if p.lite != nil {
		return p.lite.Query(ctx, sql, args...)
	}
	return p.pg.Query(ctx, sql, args...)
}

func (p *Pool) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	if p.lite != nil {
		return p.lite.QueryRow(ctx, sql, args...)
	}
	return p.pg.QueryRow(ctx, sql, args...)
}

func (p *Pool) Begin(ctx context.Context) (pgx.Tx, error) {
	if p.lite != nil {
		return p.lite.Begin(ctx)
	}
	return p.pg.Begin(ctx)
}

func (p *Pool) Ping(ctx context.Context) error {
	if p.lite != nil {
		return p.lite.db.PingContext(ctx)
	}
	return p.pg.Ping(ctx)
}

func New(ctx context.Context, dsn string) (*Pool, error) {
	if dsn == "" {
		return nil, errors.New("db: DSN is empty")
	}
	if isSQLiteDSN(dsn) {
		return openSQLite(ctx, dsn)
	}

	dsn = normaliseDSN(dsn)

	pgxCfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("db: parse DSN: %w", err)
	}

	// Default sized for a prod Postgres with max_connections=500+
	// (managed or self-hosted). 200 covers ~5K req/s steady-state on the gateway
	// because the credential + model + plan caches absorb ~95% of reads.
	// For a smaller Postgres or one shared with other services, lower
	// via FLUXRT_GATEWAY_DB_MAX_CONNS; for >10K req/s put PgBouncer
	// or pgcat in front and crank this to 800+.
	maxConns := int32(200)
	if v := os.Getenv("FLUXRT_GATEWAY_DB_MAX_CONNS"); v != "" {
		var n int
		if _, err := fmt.Sscanf(v, "%d", &n); err == nil && n > 0 {
			maxConns = int32(n)
		}
	}
	pgxCfg.MaxConns = maxConns
	pgxCfg.MinConns = 10
	pgxCfg.MaxConnLifetime = 30 * time.Minute
	// Release idle conns aggressively so a burst doesn't keep the pool at max
	// long after the burst ends, freeing budget for other clients.
	pgxCfg.MaxConnIdleTime = 60 * time.Second
	pgxCfg.HealthCheckPeriod = 30 * time.Second
	// Larger statement cache + Simple Protocol for read-heavy hot path. Most
	// of our hot-path queries are repeated identical SELECTs (counters,
	// providers, models); the prepared-statement cache amortises parse +
	// plan across requests.
	pgxCfg.ConnConfig.StatementCacheCapacity = 512

	pgxCfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		// RLS policies on gateway_* tables read current_setting('app.is_admin').
		// The "app" namespace matches the SQL helper fluxrt_is_admin() defined
		// in the migrations. We run as the table owner so RLS would bypass
		// regardless, but we keep the session var correct for any future role.
		_, err := conn.Exec(ctx, "SET app.is_admin = 'true'")
		if err != nil {
			log.Warn().Err(err).Msg("set app.is_admin failed on new conn")
		}
		return err
	}

	pool, err := pgxpool.NewWithConfig(ctx, pgxCfg)
	if err != nil {
		return nil, fmt.Errorf("db: pool create: %w", err)
	}

	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("db: ping failed: %w", err)
	}

	log.Info().
		Str("host", pgxCfg.ConnConfig.Host).
		Uint16("port", pgxCfg.ConnConfig.Port).
		Str("database", pgxCfg.ConnConfig.Database).
		Str("user", pgxCfg.ConnConfig.User).
		Int32("max_conns", pgxCfg.MaxConns).
		Msg("db pool ready")

	out := &Pool{pg: pool}
	if err := pool.QueryRow(ctx, `SELECT to_regclass('public.users') IS NOT NULL`).Scan(&out.SharedUsers); err != nil {
		pool.Close()
		return nil, fmt.Errorf("db: probe users table: %w", err)
	}
	return out, nil
}

func (p *Pool) Close() {
	if p == nil {
		return
	}
	if p.lite != nil {
		_ = p.lite.db.Close()
	}
	if p.pg != nil {
		p.pg.Close()
	}
}

func normaliseDSN(dsn string) string {
	if strings.HasPrefix(dsn, "postgresql+asyncpg://") {
		dsn = strings.Replace(dsn, "postgresql+asyncpg://", "postgresql://", 1)
	}
	if strings.HasPrefix(dsn, "postgres+asyncpg://") {
		dsn = strings.Replace(dsn, "postgres+asyncpg://", "postgres://", 1)
	}
	dsn = rewriteSSLParam(dsn)
	return dsn
}

func rewriteSSLParam(dsn string) string {
	idx := strings.Index(dsn, "?")
	if idx < 0 {
		return dsn
	}
	base, query := dsn[:idx], dsn[idx+1:]
	parts := strings.Split(query, "&")
	for i, p := range parts {
		eq := strings.Index(p, "=")
		if eq < 0 {
			continue
		}
		key := p[:eq]
		val := p[eq+1:]
		if key == "ssl" {
			switch strings.ToLower(val) {
			case "true", "require":
				parts[i] = "sslmode=require"
			case "false", "disable":
				parts[i] = "sslmode=disable"
			default:
				parts[i] = "sslmode=" + val
			}
		}
	}
	return base + "?" + strings.Join(parts, "&")
}
