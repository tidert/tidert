package indexer

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestChaos_CDC_ServerRestart_SupervisedResume(t *testing.T) {
	url := os.Getenv("PG_CHAOS_URL")
	cname := os.Getenv("PG_CHAOS_CONTAINER")
	if url == "" || cname == "" {
		t.Skip("set PG_CHAOS_URL and PG_CHAOS_CONTAINER")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer pool.Close()

	slot, pub, tbl := "chaosr_slot", "chaosr_pub", "chaosr_items"
	_, _ = pool.Exec(ctx, `DROP TABLE IF EXISTS `+tbl)
	_, _ = pool.Exec(ctx, `DROP PUBLICATION IF EXISTS `+pub)
	_, _ = pool.Exec(ctx, `SELECT pg_drop_replication_slot('`+slot+`') FROM pg_replication_slots WHERE slot_name='`+slot+`'`)
	if _, err := pool.Exec(ctx, `CREATE TABLE `+tbl+` (id int PRIMARY KEY, name text)`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `SELECT pg_drop_replication_slot('`+slot+`') FROM pg_replication_slots WHERE slot_name='`+slot+`'`)
		_, _ = pool.Exec(ctx, `DROP PUBLICATION IF EXISTS `+pub)
		_, _ = pool.Exec(ctx, `DROP TABLE IF EXISTS `+tbl)
	})

	registerLoad()
	svc := NewService(NewMemCursor(), 4)
	sink := newRecordingSink()
	spec := SourceSpec{Name: "chaosr", Type: "database", KB: "kb",
		Triggers: []Trigger{{Type: "cdc"}},
		Opts: map[string]any{
			"dsn": url, "id_column": "id", "text_columns": []string{"name"},
			"cdc_table": tbl, "cdc_slot": slot, "cdc_publication": pub,
		}}
	svc.Register(spec, sink)
	defer svc.Shutdown(ctx)

	time.Sleep(2 * time.Second)
	if _, err := pool.Exec(ctx, `INSERT INTO `+tbl+` (id,name) VALUES (1,'before')`); err != nil {
		t.Fatal(err)
	}
	if !waitUntil(func() bool { return sink.seen("1") }, 15*time.Second) {
		t.Fatalf("pre-restart: row 1 not streamed")
	}
	t.Log("pre-restart row streamed; killing Postgres container")
	beforeRestarts := svc.Stats().WatchRestarts

	if out, err := exec.Command("docker", "restart", "-t", "3", cname).CombinedOutput(); err != nil {
		t.Fatalf("docker restart failed: %v: %s", err, out)
	}
	t.Log("container restarted; waiting for readiness")

	if !waitUntil(func() bool {
		c, err := pgxpool.New(ctx, url)
		if err != nil {
			return false
		}
		defer c.Close()
		cc, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		return c.Ping(cc) == nil
	}, 60*time.Second) {
		t.Fatal("Postgres never came back")
	}
	t.Log("Postgres back up")

	var streamed bool
	for attempt := 0; attempt < 12 && !streamed; attempt++ {
		id := fmt.Sprintf("%d", 100+attempt)

		_, _ = pool.Exec(ctx, `INSERT INTO `+tbl+` (id,name) VALUES ($1,'after')`, 100+attempt)
		if waitUntil(func() bool { return sink.seen(id) }, 8*time.Second) {
			streamed = true
			t.Logf("post-restart row %s streamed — supervised resume works", id)
		}
	}
	afterRestarts := svc.Stats().WatchRestarts
	t.Logf("WatchRestarts: before=%d after=%d (supervise backoff fired)", beforeRestarts, afterRestarts)

	if !streamed {
		t.Errorf("post-restart change never streamed; supervised CDC did not resume after container bounce")
	}
	if afterRestarts <= beforeRestarts {
		t.Logf("NOTE: WatchRestarts did not increase (=%d). Either the watch never errored or backoff metric not bumped.", afterRestarts)
	}
}
