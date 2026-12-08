package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/config"
)

type fakeUsageGateway struct {
	calls atomic.Int64
	days  atomic.Value
	body  atomic.Value
}

func budgetHarness(t *testing.T, budget *schema.MemberBudget) (*Daemon, *budgetEngine, *fakeUsageGateway, budgetKey) {
	t.Helper()
	h, _ := teamChannelHarness(t)
	d := h.daemon
	if err := d.gdb.AutoMigrate(&models.BudgetSession{}); err != nil {
		t.Fatal(err)
	}
	gw := &fakeUsageGateway{}
	gw.body.Store(`{"sessions":[]}`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gw.calls.Add(1)
		gw.days.Store(r.URL.Query().Get("days"))
		if r.URL.Path != "/v1/usage/me/sessions" || r.Header.Get("Authorization") != "Bearer tok-alice" {
			http.Error(w, "unexpected", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(gw.body.Load().(string)))
	}))
	t.Cleanup(srv.Close)
	if d.cfg == nil {
		d.cfg = &config.Config{}
	}
	d.cfg.Workers.LLM.GatewayURL = srv.URL
	rememberUserAccessToken("alice", "tok-alice", time.Now().Add(time.Hour))
	t.Cleanup(func() { gatewayAccessCache.Delete("alice") })
	def, err := d.appMgr.GetManifest(context.Background(), "team-x")
	if err != nil {
		t.Fatal(err)
	}
	def.Channel.Members[1].Budget = budget
	return d, d.budgets(), gw, budgetKey{Principal: "alice", Channel: "team-x", Handle: "helper"}
}

func TestBudgets_AMemberWithoutBudgetCostsNothing(t *testing.T) {
	_, e, gw, _ := budgetHarness(t, nil)
	ctx := context.Background()
	lead := budgetKey{Principal: "alice", Channel: "team-x", Handle: "chat"}
	e.track(ctx, "s-lead", lead)
	e.onUsage("s-lead", 10_000)
	e.syncDue(ctx, time.Now().Add(time.Hour))
	if e.blocks(lead, schema.BudgetForTasks) || gw.calls.Load() != 0 {
		t.Fatalf("no budget: never blocked, never asks the gateway (calls=%d)", gw.calls.Load())
	}
}

func TestBudgets_LiveSpendStopsAMemberWithoutAskingTheGateway(t *testing.T) {
	_, e, gw, key := budgetHarness(t, &schema.MemberBudget{USD: 1})
	ctx := context.Background()
	gw.body.Store(`{"sessions":[
		{"session_id":"s1","cost_usd":0.6,"prompt_tokens":500,"completion_tokens":100},
		{"session_id":"s-someone-else","cost_usd":50,"prompt_tokens":1,"completion_tokens":1}
	]}`)
	e.track(ctx, "s1", key)
	e.track(ctx, "s2", key)
	now := time.Now()
	e.syncDue(ctx, now.Add(time.Minute))
	if gw.calls.Load() != 1 || gw.days.Load() != "30" {
		t.Fatalf("first figures: calls=%d days=%v", gw.calls.Load(), gw.days.Load())
	}
	if spent, _, ok := e.spend(key); !ok || spent != 0.6 {
		t.Fatalf("only the member's own sessions count: %v", spent)
	}
	if e.blocks(key, schema.BudgetForTasks) {
		t.Fatal("0.60 of 1: still working")
	}
	e.onUsage("s2", 500)
	for i := 0; i < 1000; i++ {
		e.blocks(key, schema.BudgetForTasks)
	}
	if !e.blocks(key, schema.BudgetForTasks) {
		t.Fatal("0.60 + 500 tokens at 0.001 $/token = 1.10: new work must wait")
	}
	if gw.calls.Load() != 1 {
		t.Fatalf("checks are in memory: the gateway was asked %d times", gw.calls.Load())
	}
	gw.body.Store(`{"sessions":[
		{"session_id":"s1","cost_usd":0.6,"prompt_tokens":500,"completion_tokens":100},
		{"session_id":"s2","cost_usd":0.5,"prompt_tokens":400,"completion_tokens":100}
	]}`)
	e.syncDue(ctx, now.Add(2*time.Minute))
	if gw.calls.Load() != 2 {
		t.Fatalf("an estimated overrun is confirmed quickly: calls=%d", gw.calls.Load())
	}
	if spent, _, _ := e.spend(key); spent != 1.1 {
		t.Fatalf("confirmed spend: %v", spent)
	}
	e.syncDue(ctx, now.Add(10*time.Minute))
	if gw.calls.Load() != 2 {
		t.Fatal("blocked and idle: no reading before the release interval")
	}
	e.syncDue(ctx, now.Add(40*time.Minute))
	if gw.calls.Load() != 3 {
		t.Fatal("blocked and idle: one reading per release interval to notice the window sliding")
	}
}

func TestBudgets_AnIdleMemberNeverTriggersAReading(t *testing.T) {
	_, e, gw, key := budgetHarness(t, &schema.MemberBudget{USD: 100})
	ctx := context.Background()
	gw.body.Store(`{"sessions":[{"session_id":"s1","cost_usd":1,"prompt_tokens":1000,"completion_tokens":0}]}`)
	e.track(ctx, "s1", key)
	now := time.Now()
	e.syncDue(ctx, now.Add(time.Minute))
	for h := 1; h <= 48; h++ {
		e.syncDue(ctx, now.Add(time.Duration(h)*time.Hour))
	}
	if gw.calls.Load() != 1 {
		t.Fatalf("idle for two days: %d readings instead of 1", gw.calls.Load())
	}
	e.onUsage("s1", 10)
	e.syncDue(ctx, now.Add(49*time.Hour))
	if gw.calls.Load() != 2 {
		t.Fatal("after real consumption, far from the limit, one reading once the far interval has passed")
	}
}

func TestBudgets_ThePolicyComesFromTheChannelMember(t *testing.T) {
	d, e, gw, key := budgetHarness(t, &schema.MemberBudget{USD: 1, Days: 7, OnLimit: schema.BudgetNotifyOnly, AppliesTo: []string{schema.BudgetForReviews}})
	ctx := context.Background()
	gw.body.Store(`{"sessions":[{"session_id":"s1","cost_usd":3,"prompt_tokens":10,"completion_tokens":0}]}`)
	e.track(ctx, "s1", key)
	e.syncDue(ctx, time.Now().Add(time.Minute))
	if gw.days.Load() != "7" {
		t.Fatalf("the member's window is asked: %v", gw.days.Load())
	}
	if e.blocks(key, schema.BudgetForReviews) || e.blocks(key, schema.BudgetForTasks) {
		t.Fatal("notify_only never pauses")
	}
	def, _ := d.appMgr.GetManifest(ctx, "team-x")
	def.Channel.Members[1].Budget = &schema.MemberBudget{USD: 1, Days: 7, AppliesTo: []string{schema.BudgetForReviews}}
	if !e.blocks(key, schema.BudgetForReviews) || e.blocks(key, schema.BudgetForTasks) {
		t.Fatal("a redeployed policy applies at once, and only to what it covers")
	}
	def.Channel.Members[1].Budget = nil
	if e.blocks(key, schema.BudgetForReviews) {
		t.Fatal("budget removed from the channel: the member works again")
	}
}

func TestBudgets_AGatewayOutageKeepsTheLastFigures(t *testing.T) {
	_, e, gw, key := budgetHarness(t, &schema.MemberBudget{USD: 1})
	ctx := context.Background()
	gw.body.Store(`{"sessions":[{"session_id":"s1","cost_usd":2,"prompt_tokens":10,"completion_tokens":0}]}`)
	e.track(ctx, "s1", key)
	now := time.Now()
	e.syncDue(ctx, now.Add(time.Minute))
	gw.body.Store(`not json`)
	e.onUsage("s1", 5)
	e.syncDue(ctx, now.Add(5*time.Minute))
	if !e.blocks(key, schema.BudgetForTasks) {
		t.Fatal("during an outage the last known figures still apply")
	}
}
