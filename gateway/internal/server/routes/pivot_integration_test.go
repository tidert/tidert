package routes

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/tidert/tidert/gateway/internal/auth"
	"github.com/tidert/tidert/gateway/internal/db"
	"github.com/tidert/tidert/gateway/internal/db/dbtest"
)

type pivotOut struct {
	RowKeys    []string            `json:"row_keys"`
	ColKeys    []string            `json:"col_keys"`
	RowTotals  map[string]*float64 `json:"row_totals"`
	ColTotals  map[string]*float64 `json:"col_totals"`
	Grand      *float64            `json:"grand_total"`
	HiddenRows int                 `json:"hidden_rows"`
	HiddenCols int                 `json:"hidden_cols"`
	Truncated  bool                `json:"truncated"`
	Unit       string              `json:"unit"`
	Ratio      bool                `json:"ratio"`
	Cells      []struct {
		Row   string  `json:"row"`
		Col   string  `json:"col"`
		Value float64 `json:"value"`
	} `json:"cells"`
}

func (p pivotOut) cell(r, c string) (float64, bool) {
	for _, x := range p.Cells {
		if x.Row == r && x.Col == c {
			return x.Value, true
		}
	}
	return 0, false
}

func TestPivot_EveryTotalIsTrueAndNothingIsHidden(t *testing.T) {
	pool, ctx := dbtest.Open(t)
	repo := db.NewUsageRepo(pool)
	day := time.Now().UTC().Truncate(24 * time.Hour).Add(-24 * time.Hour)
	ms := func(v int64) int64 { return v * int64(time.Millisecond) }
	fail := "upstream"
	code := "rate_limit"
	events := []db.UsageEvent{
		{UserID: "u1", Provider: "a", LatencyMS: 100, LatencyNS: ms(100), TotalCostUSD: 1, At: day.Add(time.Hour)},
		{UserID: "u1", Provider: "a", LatencyMS: 300, LatencyNS: ms(300), TotalCostUSD: 1, At: day.Add(2 * time.Hour)},
		{UserID: "u1", Provider: "b", LatencyMS: 1000, LatencyNS: ms(1000), TotalCostUSD: 2, At: day.Add(25 * time.Hour)},
		{UserID: "u1", Provider: "b", LatencyMS: 9000, LatencyNS: ms(9000), ErrorClass: &fail, ErrorCode: &code, At: day.Add(25 * time.Hour)},
		{UserID: "u1", Provider: "b", LatencyMS: 0, CacheHit: true, At: day.Add(25 * time.Hour)},
		{UserID: "u2", Provider: "a", LatencyMS: 200, LatencyNS: ms(200), TotalCostUSD: 0.5, At: day.Add(3 * time.Hour)},
		{UserID: "u3", Provider: "", LatencyMS: 50, LatencyNS: ms(50), TotalCostUSD: 0.25, At: day.Add(26 * time.Hour)},
	}
	for _, e := range events {
		e.Model, e.Kind = "m", "chat"
		if err := repo.Insert(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	h := &AdminHandler{DB: pool, MaxDays: 365}
	get := func(qs string) pivotOut {
		t.Helper()
		rec := httptest.NewRecorder()
		h.UsagePivot(rec, httptest.NewRequest("GET", "/admin/usage/pivot?days=7&"+qs, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d %s", qs, rec.Code, rec.Body.String())
		}
		var p pivotOut
		if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	near := func(v *float64, want float64) bool { return v != nil && math.Abs(*v-want) < 1e-6 }

	p := get("row=user_id&col=provider&value=requests")
	if len(p.RowKeys) != 3 || p.RowKeys[0] != "u1" || p.RowKeys[1] != "u2" {
		t.Fatalf("the biggest user must come first: %v", p.RowKeys)
	}
	if v, ok := p.cell("u3", "unknown"); !ok || v != 1 {
		t.Fatalf("a call with no provider is shown as unknown, never as an empty column: %v", p.ColKeys)
	}

	p = get("row=user_id&col=provider&value=avg_latency_ms")
	if !p.Ratio || p.Unit != "ms" || !near(p.Grand, (100+300+1000+200+50)/5.0) || !near(p.RowTotals["u1"], (100+300+1000)/3.0) {
		t.Fatalf("an average total is the average of the calls, never a sum of averages: grand %v u1 %v", p.Grand, p.RowTotals["u1"])
	}
	if v, ok := p.cell("u1", "b"); !ok || v != 1000 {
		t.Fatalf("failed calls and cache hits must not count as fast or slow: %v", v)
	}

	p = get("row=user_id&col=provider&value=cost_usd&max_cols=1&others=1")
	if p.HiddenCols != 2 || p.ColKeys[len(p.ColKeys)-1] != pivotOther || !p.Truncated {
		t.Fatalf("hidden columns must be gathered in Other: %v hidden %d", p.ColKeys, p.HiddenCols)
	}
	for _, r := range p.RowKeys {
		sum := 0.0
		for _, c := range p.ColKeys {
			v, _ := p.cell(r, c)
			sum += v
		}
		if !near(p.RowTotals[r], sum) {
			t.Fatalf("row %s total %v but its cells add up to %v", r, *p.RowTotals[r], sum)
		}
	}
	if !near(p.Grand, 4.75) || !near(p.ColTotals[pivotOther], 4.75-2.5) || p.ColKeys[0] != "a" {
		t.Fatalf("grand %v other %v cols %v", *p.Grand, *p.ColTotals[pivotOther], p.ColKeys)
	}

	p = get("row=day&col=provider&value=requests&max_rows=1")
	want := day.Add(24 * time.Hour).Format(time.RFC3339)
	if len(p.RowKeys) != 1 || p.RowKeys[0] != want || p.HiddenRows != 1 {
		t.Fatalf("days must read the same on every database and keep the latest: %v want %s", p.RowKeys, want)
	}
	p = get("row=day&col=provider&value=requests")
	if len(p.RowKeys) != 2 || p.RowKeys[0] != day.Format(time.RFC3339) {
		t.Fatalf("days in order: %v", p.RowKeys)
	}

	p = get("row=error_code&col=provider&value=error_rate")
	if v, ok := p.cell("rate_limit", "b"); !ok || v != 1 {
		t.Fatalf("error code cell %v %v", v, p.Cells)
	}
	if !near(p.Grand, 1.0/7) {
		t.Fatalf("error rate %v", *p.Grand)
	}

	for _, qs := range []string{"row=nope&col=model", "row=model&col=model", "row=model&col=user_id&value=drop"} {
		rec := httptest.NewRecorder()
		h.UsagePivot(rec, httptest.NewRequest("GET", "/admin/usage/pivot?"+qs, nil))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status %d", qs, rec.Code)
		}
	}
}

func TestUsageMePivot_OnlyTheCallersCallsWithTrueTotals(t *testing.T) {
	pool, ctx := dbtest.Open(t)
	repo := db.NewUsageRepo(pool)
	day := time.Now().UTC().Truncate(24 * time.Hour).Add(-24 * time.Hour)
	ms := func(v int64) int64 { return v * int64(time.Millisecond) }
	fail := "upstream"
	for _, e := range []db.UsageEvent{
		{UserID: "me", Model: "m1", LatencyMS: 100, LatencyNS: ms(100), At: day.Add(23*time.Hour + 30*time.Minute)},
		{UserID: "me", Model: "m1", LatencyMS: 300, LatencyNS: ms(300), At: day.Add(25 * time.Hour)},
		{UserID: "me", Model: "m1", LatencyMS: 5000, LatencyNS: ms(5000), ErrorClass: &fail, At: day.Add(25 * time.Hour)},
		{UserID: "someone-else", Model: "m1", LatencyMS: 9000, LatencyNS: ms(9000), At: day.Add(25 * time.Hour)},
	} {
		e.Provider, e.Kind = "p", "chat"
		if err := repo.Insert(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	uh := &UserHandler{DB: pool, MaxDays: 365}
	get := func(qs string) (int, pivotOut) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/v1/usage/me/pivot?days=7&"+qs, nil).WithContext(auth.WithPrincipal(ctx, &auth.Principal{UserID: "me"}))
		uh.UsageMePivot(rec, req)
		var p pivotOut
		_ = json.Unmarshal(rec.Body.Bytes(), &p)
		return rec.Code, p
	}
	code, p := get("row=model&col=day&value=avg_latency_ms")
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if p.Grand == nil || *p.Grand != 200 {
		t.Fatalf("average over the caller's successful calls only, got %v", p.Grand)
	}
	if len(p.ColKeys) != 2 || p.ColKeys[0] != day.Format(time.RFC3339) {
		t.Fatalf("a call at 23:30 UTC belongs to its UTC day: %v", p.ColKeys)
	}
	_, p = get("row=model&col=day&value=requests")
	if p.Grand == nil || *p.Grand != 3 {
		t.Fatalf("another user's calls must never be counted: %v", p.Grand)
	}
	_, p = get("row=model&col=day&value=error_rate")
	if p.Grand == nil || math.Abs(*p.Grand-1.0/3) > 1e-6 {
		t.Fatalf("error rate %v", p.Grand)
	}
}
