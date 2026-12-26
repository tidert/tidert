package live_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/tidert/tidert/gateway/internal/db/dbtest"
	"github.com/tidert/tidert/gateway/internal/live"
)

func TestTwoGatewaysOnOneDatabaseShowOneView(t *testing.T) {
	if dbtest.Dialect() == "sqlite" {
		t.Skip("one machine only on SQLite")
	}
	pool, ctx := dbtest.Open(t)
	shared := live.PGShared{DB: pool}
	a := &live.Hub{Instance: "a", Registry: live.NewRegistry(), Window: live.NewWindow(), Shared: shared}
	b := &live.Hub{Instance: "b", Registry: live.NewRegistry(), Window: live.NewWindow(), Shared: shared}
	b.Registry.Begin(live.Call{SessionID: "on-b", UserID: "u", Started: time.Now()})
	b.Window.Add(live.Done{At: time.Now(), SessionID: "done-on-b", Tokens: 7})
	run, stop := context.WithCancel(ctx)
	defer stop()
	b.Publish(run)

	time.Sleep(2500 * time.Millisecond)
	var rows int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM gateway_live_parts`).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 0 {
		t.Fatalf("%d rows written while nobody watched", rows)
	}

	frames, cancel := a.Subscribe()
	defer cancel()
	deadline := time.After(6 * time.Second)
	for {
		select {
		case raw := <-frames:
			var v live.View
			if err := json.Unmarshal(raw, &v); err != nil {
				t.Fatal(err)
			}
			if v.Instances == 2 && v.Stats.RunningNow == 1 && v.Stats.Requests == 1 && len(v.Working.Items) == 2 && v.Working.Items[0].SessionID == "on-b" {
				return
			}
		case <-deadline:
			t.Fatal("the call running on the other gateway never reached the view")
		}
	}
}
