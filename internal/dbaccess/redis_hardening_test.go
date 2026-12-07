package dbaccess

import (
	"context"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func redisReachable(t *testing.T) {
	t.Helper()
	opt, err := redis.ParseURL(redisDSN())
	if err != nil {
		t.Fatal(err)
	}
	cli := redis.NewClient(opt)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if cli.Ping(ctx).Err() != nil {
		_ = cli.Close()
		t.Skipf("no redis at %s", redisDSN())
	}
	_ = cli.Close()
}

func TestRedisAccess_QuotedValueWithSpaces(t *testing.T) {
	redisReachable(t)
	ctx := context.Background()
	db, err := Open(ctx, ConnConfig{Kind: "redis", DSN: redisDSN(), Security: SecurityPolicy{Mode: "read_write"}})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()

	if _, err := db.Query(ctx, `SET dbaccess_test_greeting "hello world"`); err != nil {
		t.Fatalf("SET with a quoted multi-word value must succeed: %v", err)
	}
	res, err := db.Query(ctx, "GET dbaccess_test_greeting")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	if len(res.Rows) == 0 || res.Rows[0]["value"] != "hello world" {
		t.Fatalf("expected \"hello world\", got %+v", res.Rows)
	}
}

func TestRedisAccess_FunctionLoadFcallDenied(t *testing.T) {
	redisReachable(t)
	ctx := context.Background()
	db, err := Open(ctx, ConnConfig{Kind: "redis", DSN: redisDSN(), Security: SecurityPolicy{Mode: "read_write"}})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()

	loadCmd := "FUNCTION LOAD \"#!lua name=dbaccesstest\nredis.register_function('dbaccess_nuke', function(keys, args) return redis.call('flushall') end)\""
	if _, err := db.Query(ctx, loadCmd); err == nil {
		t.Fatal("FUNCTION LOAD must be denied - it can register a function that calls any command internally")
	}
	if _, err := db.Query(ctx, "FCALL dbaccess_nuke 0"); err == nil {
		t.Fatal("FCALL must be denied")
	}
}
