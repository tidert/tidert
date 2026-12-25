package quota

import (
	"context"
	"testing"
	"time"

	"github.com/tidert/tidert/gateway/internal/db/dbtest"
)

func turn(t *testing.T, e *Engine, sid string, served bool) {
	t.Helper()
	b, _, release := e.Admit(WithSessionID(context.Background(), sid), "u1")
	if b != nil {
		t.Fatalf("turn in %s refused: %+v", sid, b)
	}
	if served {
		e.RecordConversationMessage("u1", sid)
	}
	release()
}

func refusal(e *Engine, sid string) *BlockInfo {
	b, _, release := e.Admit(WithSessionID(context.Background(), sid), "u1")
	if b == nil {
		release()
	}
	return b
}

func TestConversations_AConversationStopsAtItsMessageLimitAndTheNextOneStartsFresh(t *testing.T) {
	e := syncTestEngine(&Definition{MessagesPerSession: ptrInt(2)})
	turn(t, e, "a", true)
	turn(t, e, "a", false)
	turn(t, e, "a", true)
	b := refusal(e, "a")
	if b == nil || b.Reason != "session_messages_exceeded" || b.Metric != "messages_per_session" || b.Limit != 2 || b.Actual != 2 {
		t.Fatalf("two served calls fill a limit of two, a call that failed does not count: %+v", b)
	}
	if b := refusal(e, "b"); b != nil {
		t.Fatalf("a new conversation starts at zero: %+v", b)
	}
	if e.CheckBlock("u1") != nil {
		t.Fatal("a full conversation must not block the user's others")
	}
}

func TestConversations_CallsInFlightCountSoABurstCannotPassTheMessageLimit(t *testing.T) {
	e := syncTestEngine(&Definition{MessagesPerSession: ptrInt(2)})
	ctx := WithSessionID(context.Background(), "a")
	for i := range 2 {
		if b, _, _ := e.Admit(ctx, "u1"); b != nil {
			t.Fatalf("call %d: %+v", i+1, b)
		}
	}
	if b, _, _ := e.Admit(ctx, "u1"); b == nil {
		t.Fatal("two calls in flight fill a limit of two")
	}
}

func TestConversations_ACallRefusedByAnotherLimitTakesNoPlace(t *testing.T) {
	e := syncTestEngine(&Definition{MessagesPerSession: ptrInt(1), Requests: &Metric{PerDay: &Rule{Limit: 1}}})
	e.Record("u1", []Increment{{Metric: "requests", Delta: 1}})
	if b := refusal(e, "a"); b == nil || b.Metric != "requests" {
		t.Fatalf("the request limit refuses: %+v", b)
	}
	sh := e.shard("u1")
	sh.mu.RLock()
	defer sh.mu.RUnlock()
	if c := sh.convs["u1"]["a"]; c == nil || c.inflight != 0 || c.local != 0 {
		t.Fatalf("nothing held: %+v", c)
	}
}

func TestConversations_AConversationStopsWhenItsTimeIsUp(t *testing.T) {
	e := syncTestEngine(&Definition{SessionDurationSecs: ptrInt(60)})
	turn(t, e, "a", true)
	sh := e.shard("u1")
	sh.mu.Lock()
	started := time.Now().Add(-61 * time.Second)
	sh.convs["u1"]["a"].started = started
	sh.mu.Unlock()
	b := refusal(e, "a")
	if b == nil || b.Reason != "session_duration_exceeded" || b.Limit != 60 || !b.BlockedUntil.Equal(started.Add(time.Minute)) {
		t.Fatalf("61 s after its first call a 60 s conversation ends: %+v", b)
	}
	if b := refusal(e, "b"); b != nil {
		t.Fatalf("a new conversation has its own time: %+v", b)
	}
}

func TestConversations_CountsAndStartAreSharedAcrossInstancesAndSurviveARestart(t *testing.T) {
	pool, ctx := dbtest.Open(t)
	reg := NewRegistry(pool, time.Hour, time.Hour)
	reg.plansLoaded = time.Now()
	seedUser(reg, "u1", "two", &Definition{MessagesPerSession: ptrInt(3), SessionDurationSecs: ptrInt(3600)})
	a, b := NewEngine(pool, reg), NewEngine(pool, reg)
	turn(t, a, "s", true)
	if refusal(b, "s") != nil {
		t.Fatal("one message of three")
	}
	turn(t, a, "s", true)
	turn(t, b, "s", true)
	for _, e := range []*Engine{a, b, a} {
		if err := e.syncConversations(ctx); err != nil {
			t.Fatal(err)
		}
	}
	for name, e := range map[string]*Engine{"a": a, "b": b} {
		if blk := refusal(e, "s"); blk == nil || blk.Actual != 3 {
			t.Fatalf("%s must see the three messages sent through both: %+v", name, blk)
		}
	}
	restarted := NewEngine(pool, reg)
	if blk := refusal(restarted, "s"); blk == nil || blk.Reason != "session_messages_exceeded" {
		t.Fatalf("a restarted gateway reads the conversation back: %+v", blk)
	}
	if _, err := pool.Exec(ctx, `UPDATE gateway_session_usage SET messages = 0, started_ns = $1`, time.Now().Add(-2*time.Hour).UnixNano()); err != nil {
		t.Fatal(err)
	}
	fresh := NewEngine(pool, reg)
	if blk := refusal(fresh, "s"); blk == nil || blk.Reason != "session_duration_exceeded" {
		t.Fatalf("the start is shared too: %+v", blk)
	}
}

func TestConversations_OldConversationsAreRemovedAfterTheRetention(t *testing.T) {
	pool, ctx := dbtest.Open(t)
	reg := NewRegistry(pool, time.Hour, time.Hour)
	reg.plansLoaded = time.Now()
	seedUser(reg, "u1", "two", &Definition{MessagesPerSession: ptrInt(3)})
	e := NewEngine(pool, reg)
	e.SetConversationRetention(24 * time.Hour)
	turn(t, e, "old", true)
	if err := e.syncConversations(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE gateway_session_usage SET updated_ns = $1`, time.Now().Add(-25*time.Hour).UnixNano()); err != nil {
		t.Fatal(err)
	}
	e.lastConvPurge = time.Time{}
	if err := e.syncConversations(ctx); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM gateway_session_usage`).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Fatalf("%d rows kept past the retention", left)
	}
}
