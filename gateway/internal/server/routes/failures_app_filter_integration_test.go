//go:build integration

package routes

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/tidert/tidert/gateway/internal/db/dbtest"
	"github.com/tidert/tidert/gateway/internal/traces"
)

func TestFailuresAndOccurrences_FilterByAppIDIncludingRootSpanApp(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	pool, ctx := dbtest.Open(t)
	s := traces.NewStore(pool, traces.Options{
		RetentionDays: 7,
		Workers:       1,
		BatchSize:     50,
		Now:           func() time.Time { return now },
	})
	s.KeepOnce(ctx)
	t.Cleanup(s.Shutdown)

	const (
		billingTrace = "000000000000000000000000000000b1"
		supportTrace = "000000000000000000000000000000c2"
		modelTrace   = "000000000000000000000000000000d3"
	)

	// Child tool spans often carry an empty AppID while the root turn span records the application.
	s.Record([]traces.Span{
		{
			TraceID: billingTrace, SpanID: "0000000000000001", ParentSpanID: "",
			OwnerID: "u1", Service: "tide", Name: "agent turn",
			StartNs: now.Add(-2 * time.Minute).UnixNano(), EndNs: now.Add(-time.Minute).UnixNano(),
			AppID: "billing", SessionID: "s-billing", UserID: "end-user-1",
		},
		{
			TraceID: billingTrace, SpanID: "0000000000000002", ParentSpanID: "0000000000000001",
			OwnerID: "u1", Service: "tide", Name: "tool lookup_invoice",
			StartNs: now.Add(-90 * time.Second).UnixNano(), EndNs: now.Add(-89 * time.Second).UnixNano(),
			IsError: true, StatusMessage: "invoice service unavailable",
			AppID: "", SessionID: "s-billing",
		},
		{
			TraceID: supportTrace, SpanID: "0000000000000001", ParentSpanID: "",
			OwnerID: "u1", Service: "tide", Name: "agent turn",
			StartNs: now.Add(-2 * time.Minute).UnixNano(), EndNs: now.Add(-time.Minute).UnixNano(),
			AppID: "support", SessionID: "s-support", UserID: "end-user-2",
		},
		{
			TraceID: supportTrace, SpanID: "0000000000000002", ParentSpanID: "0000000000000001",
			OwnerID: "u1", Service: "tide", Name: "tool lookup_invoice",
			StartNs: now.Add(-80 * time.Second).UnixNano(), EndNs: now.Add(-79 * time.Second).UnixNano(),
			IsError: true, StatusMessage: "invoice service unavailable",
			AppID: "", SessionID: "s-support",
		},
		{
			TraceID: modelTrace, SpanID: "0000000000000001", ParentSpanID: "",
			OwnerID: "u1", Service: "gateway", Name: "chat gpt-4o-mini",
			StartNs: now.Add(-70 * time.Second).UnixNano(), EndNs: now.Add(-69 * time.Second).UnixNano(),
			IsError: true, StatusMessage: "upstream_error: rate_limit — Rate limit reached",
			AppID: "support",
		},
	})

	deadline := time.Now().Add(10 * time.Second)
	for s.Written()+s.Dropped() < 5 {
		if time.Now().After(deadline) {
			t.Fatalf("spans not written: written=%d dropped=%d", s.Written(), s.Dropped())
		}
		time.Sleep(20 * time.Millisecond)
	}

	th := &TracesHandler{
		Store:         s,
		RetentionDays: 7,
		RequireAdmin:  func(http.ResponseWriter, *http.Request) bool { return true },
	}

	checkFailures := func(target string, handler http.HandlerFunc) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Header.Set("X-Runtime-User-Id", "u1")
		rec := httptest.NewRecorder()
		handler(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%s", target, rec.Code, rec.Body.String())
		}
		var body struct {
			Causes []traces.Cause `json:"causes"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode %s: %v", target, err)
		}
		if len(body.Causes) != 1 || body.Causes[0].Step != "lookup_invoice" || body.Causes[0].Count != 1 || body.Causes[0].Traces != 1 {
			t.Fatalf("GET %s expected 1 billing cause with count=1, got %+v", target, body.Causes)
		}
	}

	checkOccurrences := func(target string, handler http.HandlerFunc) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Header.Set("X-Runtime-User-Id", "u1")
		rec := httptest.NewRecorder()
		handler(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%s", target, rec.Code, rec.Body.String())
		}
		var body struct {
			Items []traces.Occurrence `json:"items"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode %s: %v", target, err)
		}
		if len(body.Items) != 1 || body.Items[0].TraceID != billingTrace || body.Items[0].AppID != "billing" {
			t.Fatalf("GET %s expected 1 billing occurrence, got %+v", target, body.Items)
		}
	}

	checkFailures("/admin/traces/failures?app_id=billing", th.Failures)
	checkOccurrences("/admin/traces/failures/occurrences?kind=tool&step=lookup_invoice&message=invoice+service+unavailable&app_id=billing", th.FailureOccurrences)
	checkFailures("/me/traces/failures?app_id=billing", th.FailuresMine)
	checkOccurrences("/me/traces/failures/occurrences?kind=tool&step=lookup_invoice&message=invoice+service+unavailable&app_id=billing", th.FailureOccurrencesMine)
}
