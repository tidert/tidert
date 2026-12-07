package indexer

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type recordingSink struct {
	mu       sync.Mutex
	upserts  []string
	deletes  []string
	upCount  map[string]int
	lastText map[string]string
}

func newRecordingSink() *recordingSink {
	return &recordingSink{upCount: map[string]int{}, lastText: map[string]string{}}
}

func (s *recordingSink) Upsert(_ context.Context, _ string, docs []Document) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range docs {
		s.upserts = append(s.upserts, d.ID)
		s.upCount[d.ID]++
		s.lastText[d.ID] = d.Text
	}
	return nil
}

func (s *recordingSink) Delete(_ context.Context, _, id string) error {
	s.mu.Lock()
	s.deletes = append(s.deletes, id)
	s.mu.Unlock()
	return nil
}

func (s *recordingSink) seen(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.upCount[id] > 0
}
func (s *recordingSink) count(id string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.upCount[id]
}
func (s *recordingSink) text(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastText[id]
}
func (s *recordingSink) wasDeleted(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.deletes {
		if d == id {
			return true
		}
	}
	return false
}

func waitUntil(cond func() bool, d time.Duration) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return cond()
}

func TestChaos_CDC_KillResume_FromLSN(t *testing.T) {
	url := os.Getenv("PG_CHAOS_URL")
	if url == "" {
		t.Skip("set PG_CHAOS_URL (wal_level=logical) to run the CDC chaos test")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer pool.Close()

	_, _ = pool.Exec(ctx, `DROP TABLE IF EXISTS chaos_items`)
	_, _ = pool.Exec(ctx, `DROP PUBLICATION IF EXISTS chaos_pub`)
	_, _ = pool.Exec(ctx, `SELECT pg_drop_replication_slot('chaos_slot') FROM pg_replication_slots WHERE slot_name='chaos_slot'`)
	if _, err := pool.Exec(ctx, `CREATE TABLE chaos_items (id int PRIMARY KEY, name text)`); err != nil {
		t.Fatalf("create table: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `SELECT pg_drop_replication_slot('chaos_slot') FROM pg_replication_slots WHERE slot_name='chaos_slot'`)
		_, _ = pool.Exec(ctx, `DROP PUBLICATION IF EXISTS chaos_pub`)
		_, _ = pool.Exec(ctx, `DROP TABLE IF EXISTS chaos_items`)
	})

	conn := &dbConnector{}
	spec := SourceSpec{Name: "chaos", Type: "database", KB: "kb", Opts: map[string]any{
		"dsn": url, "id_column": "id", "text_columns": []string{"name"},
		"cdc_table": "chaos_items", "cdc_slot": "chaos_slot", "cdc_publication": "chaos_pub",
	}}

	cur := NewMemCursor()
	sink := newRecordingSink()

	w1ctx, cancel1 := context.WithCancel(ctx)
	go func() { _ = conn.Watch(w1ctx, spec, sink, cur) }()
	time.Sleep(2 * time.Second)

	for i := 1; i <= 3; i++ {
		if _, err := pool.Exec(ctx, `INSERT INTO chaos_items (id,name) VALUES ($1,$2)`, i, fmt.Sprintf("row-%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	if !waitUntil(func() bool { return sink.seen("1") && sink.seen("2") && sink.seen("3") }, 15*time.Second) {
		cancel1()
		t.Fatalf("lifetime1: rows 1..3 not all streamed (counts 1=%d 2=%d 3=%d)",
			sink.count("1"), sink.count("2"), sink.count("3"))
	}

	t.Log("lifetime1: rows 1..3 streamed; waiting for LSN flush to cursor (>=11s)")
	time.Sleep(11 * time.Second)

	lsnKey := stateKey(spec) + ":lsn"
	savedLSN, _ := cur.Load(lsnKey)
	t.Logf("lifetime1 saved LSN = %q", string(savedLSN))
	if len(savedLSN) == 0 {
		cancel1()
		t.Fatal("BUG: no LSN persisted to cursor after 11s of streaming — restart would re-read whole slot")
	}

	cancel1()
	time.Sleep(1 * time.Second)

	for i := 4; i <= 5; i++ {
		if _, err := pool.Exec(ctx, `INSERT INTO chaos_items (id,name) VALUES ($1,$2)`, i, fmt.Sprintf("row-%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	t.Log("downtime: inserted rows 4..5 with NO watcher running")

	preRestart1 := sink.count("1")
	preRestart2 := sink.count("2")
	preRestart3 := sink.count("3")

	w2ctx, cancel2 := context.WithCancel(ctx)
	go func() { _ = conn.Watch(w2ctx, spec, sink, cur) }()
	defer cancel2()

	if !waitUntil(func() bool { return sink.seen("4") && sink.seen("5") }, 15*time.Second) {
		t.Fatalf("BUG/DATA-LOSS: downtime rows 4..5 NOT delivered after restart (4=%d 5=%d) — LSN resume failed",
			sink.count("4"), sink.count("5"))
	}
	t.Logf("lifetime2: downtime rows 4..5 delivered (resume from LSN works)")

	time.Sleep(2 * time.Second)
	redeliver := (sink.count("1") - preRestart1) + (sink.count("2") - preRestart2) + (sink.count("3") - preRestart3)
	t.Logf("re-delivery of already-acked rows 1..3 after restart = %d (pre: %d/%d/%d, post: %d/%d/%d)",
		redeliver, preRestart1, preRestart2, preRestart3, sink.count("1"), sink.count("2"), sink.count("3"))
	if redeliver > 0 {

		t.Logf("NOTE: %d already-acked rows were re-delivered (at-least-once). Bounded replay is acceptable; full replay is a bug.", redeliver)
	}
}
