package app

import (
	"context"
	"testing"
	"time"

	"github.com/tidert/tidert/gateway/internal/config"
	"github.com/tidert/tidert/gateway/internal/db"
	"github.com/tidert/tidert/gateway/internal/db/dbtest"
)

func TestShutdown_TheGatewayStopsPromptlyAndKeepsTheLastQuotaCounts(t *testing.T) {
	id := newIssuer(t)
	up := newUpstream(t)
	dsn := ""
	g := newGateway(t, func(c *config.Config) { id.trust(c); dsn = c.DatabaseURL })
	g.routeAs(up, "m1", "up-model", id.token(t, "admin-1", "roles", []string{"admin"}))
	up.reply = jsonReply("ok")
	if code, _ := g.do("POST", "/v1/chat/completions", chatOf("q"), bearer(id.token(t, "hank"))...); code != 200 {
		t.Fatal("request")
	}
	time.Sleep(50 * time.Millisecond)

	closed := make(chan struct{})
	go func() { g.app.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		t.Fatal("the gateway did not finish stopping in 10 s")
	}

	pool, err := db.New(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM gateway_quota_counters WHERE user_id = 'hank' AND metric = 'requests'`).Scan(&n); err != nil || n == 0 {
		t.Fatalf("the request counted before the stop is in the database: rows=%d err=%v", n, err)
	}
}

var _ = dbtest.Dialect
