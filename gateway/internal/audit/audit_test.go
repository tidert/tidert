package audit_test

import (
	"context"
	"testing"
	"time"

	"github.com/tidert/tidert/gateway/internal/audit"
	"github.com/tidert/tidert/gateway/internal/db/dbtest"
)

func TestEveryEntryIsKeptAndFoundAgain(t *testing.T) {
	pool, ctx := dbtest.Open(t)
	run, stop := context.WithCancel(ctx)
	rec := &audit.Recorder{DB: pool, Instance: "i1"}
	rec.Start(run)
	base := time.Now().Add(-time.Hour)
	for i := 0; i < 250; i++ {
		e := audit.Entry{At: base.Add(time.Duration(i) * time.Second), ActorID: "admin", ActorKind: "admin_key", Method: "PATCH", Route: "/admin/credentials/{cred_id}", Path: "/admin/credentials/c1", TargetKind: "credentials", TargetID: "c1", Fields: []string{"enabled"}, Status: 200}
		if i%10 == 0 {
			e.ActorID, e.ActorEmail, e.Status, e.TargetKind, e.TargetID = "u7", "ops@example.com", 403, "quota/plans", "pro"
		}
		rec.Record(e)
	}
	stop()
	rec.Wait(5 * time.Second)
	rec.Record(audit.Entry{At: time.Now(), ActorID: "late", Method: "DELETE", Path: "/admin/models/x", TargetKind: "models", TargetID: "x", Status: 204})
	if written, failed := rec.Stats(); written != 251 || failed != 0 {
		t.Fatalf("written %d failed %d, want 251 and 0", written, failed)
	}

	all := []audit.Entry{}
	cursor := int64(0)
	for {
		page, err := audit.List(ctx, pool, audit.Filter{From: base.Add(-time.Minute), Until: time.Now().Add(time.Minute), Before: cursor, Limit: 100})
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, page.Entries...)
		if page.Next == "" {
			break
		}
		cursor = page.Entries[len(page.Entries)-1].ID
	}
	if len(all) != 251 {
		t.Fatalf("listed %d entries, want 251", len(all))
	}
	for i := 1; i < len(all); i++ {
		if all[i].ID >= all[i-1].ID {
			t.Fatal("entries are not newest first")
		}
	}
	if all[0].ActorID != "late" || all[0].Method != "DELETE" || all[0].Instance != "" && all[0].Instance != "i1" {
		t.Fatalf("newest = %+v", all[0])
	}

	failed, err := audit.List(ctx, pool, audit.Filter{From: base.Add(-time.Minute), Until: time.Now().Add(time.Minute), FailedOnly: true, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	if len(failed.Entries) != 25 || failed.Entries[0].Status != 403 || failed.Entries[0].ActorEmail != "ops@example.com" {
		t.Fatalf("failed = %d, first %+v", len(failed.Entries), failed.Entries[0])
	}
	byEmail, _ := audit.List(ctx, pool, audit.Filter{From: base.Add(-time.Minute), Until: time.Now().Add(time.Minute), Actor: "ops@example.com", Limit: 500})
	byTarget, _ := audit.List(ctx, pool, audit.Filter{From: base.Add(-time.Minute), Until: time.Now().Add(time.Minute), TargetKind: "credentials", TargetID: "c1", Limit: 500})
	byText, _ := audit.List(ctx, pool, audit.Filter{From: base.Add(-time.Minute), Until: time.Now().Add(time.Minute), Query: "ENABLED", Limit: 500})
	if len(byEmail.Entries) != 25 || len(byTarget.Entries) != 225 || len(byText.Entries) != 250 {
		t.Fatalf("by email %d, by target %d, by text %d", len(byEmail.Entries), len(byTarget.Entries), len(byText.Entries))
	}
	if got := byTarget.Entries[0].Fields; len(got) != 1 || got[0] != "enabled" {
		t.Fatalf("fields = %v", got)
	}
	open, err := audit.List(ctx, pool, audit.Filter{From: time.Time{}, Until: time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC), Limit: 1})
	if err != nil || len(open.Entries) != 1 {
		t.Fatalf("an open period found %d entries, err %v", len(open.Entries), err)
	}

	sum, err := audit.Summarize(ctx, pool, base.Add(-time.Minute), time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if sum.Total != 251 || sum.Failed != 25 || len(sum.Actors) != 3 || sum.Actors[0].Value != "admin" || sum.Actors[0].N != 225 {
		t.Fatalf("summary = %+v", sum)
	}
}
