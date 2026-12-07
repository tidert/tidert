package quota

import (
	"context"
	"testing"
	"time"
)

func TestProject_EmptyBalanceBlocks(t *testing.T) {
	e := syncTestEngine(nil)
	block, overage := e.CheckWithOverage(context.Background(), "proj_a")
	if block == nil || overage {
		t.Fatalf("empty prepaid balance must block: block=%+v overage=%v", block, overage)
	}
	if block.Metric != "prepaid_usd" {
		t.Errorf("block metric %q", block.Metric)
	}
}

func TestProject_FundedBalanceServesOnTheBalance(t *testing.T) {
	e := syncTestEngine(nil)
	e.SetOverageBalance("proj_a", 2.5)
	if block, overage := e.CheckWithOverage(context.Background(), "proj_a"); block != nil || !overage {
		t.Fatalf("funded project must be served and debited: block=%+v overage=%v", block, overage)
	}
	e.DebitOverageRAM("proj_a", 2.5)
	if block, _ := e.CheckWithOverage(context.Background(), "proj_a"); block == nil {
		t.Fatal("drained balance must block again")
	}
}

func TestProject_NeverUsesAPlan(t *testing.T) {
	e := syncTestEngine(nil)
	// A generous plan (no limits at all) attached to the project identity must
	// change nothing: no balance, no service.
	seedUser(e.registry, "proj_a", "unlimited", &Definition{})
	if block, overage := e.CheckWithOverage(context.Background(), "proj_a"); block == nil || overage {
		t.Fatalf("a plan must never serve a project: block=%+v overage=%v", block, overage)
	}
}

func TestProject_ResolvesToNoPlanEvenWithADefault(t *testing.T) {
	reg := NewRegistry(nil, time.Hour, time.Hour)
	reg.plansLoaded = time.Now()
	reg.defaultID = "free"
	reg.plans = map[string]*planRecord{"free": {ID: "free", IsDefault: true, Quota: &Definition{}}}
	def, pid, err := reg.ResolveForUser(context.Background(), "proj_a")
	if def != nil || pid != "" || err != nil {
		t.Fatalf("a project must resolve to no plan: def=%v plan=%q err=%v", def, pid, err)
	}
}

func TestProject_TestModeRunsOnTheCreatorsPlan(t *testing.T) {
	e := syncTestEngine(&Definition{TokensTotal: &Metric{PerCycle: &Rule{Limit: 1000}}}) // plan of "u1"
	e.SetProject("proj_a", "u1", "test")

	if got := e.BillingIdentity("proj_a"); got != "u1" {
		t.Fatalf("test mode bills the creator, got %q", got)
	}
	if block, overage := e.CheckWithOverage(context.Background(), "proj_a"); block != nil || overage {
		t.Fatalf("creator within plan: the project is served on it: block=%+v overage=%v", block, overage)
	}
	if def, pid, _ := e.registry.ResolveForUser(context.Background(), "proj_a"); def == nil || pid != "test" {
		t.Fatalf("test mode resolves to the creator's plan, got %q", pid)
	}

	e.Record("u1", []Increment{{Metric: "tokens_total", Delta: 1000}})
	if block, _ := e.CheckWithOverage(context.Background(), "proj_a"); block == nil {
		t.Fatal("creator over their plan: the project in test mode is blocked too")
	}
}

func TestProject_LiveModeIgnoresTheCreator(t *testing.T) {
	e := syncTestEngine(&Definition{TokensTotal: &Metric{PerCycle: &Rule{Limit: 1000}}})
	e.SetProject("proj_a", "u1", "live")
	if got := e.BillingIdentity("proj_a"); got != "proj_a" {
		t.Fatalf("live mode bills the project, got %q", got)
	}
	if block, _ := e.CheckWithOverage(context.Background(), "proj_a"); block == nil {
		t.Fatal("live project without balance must block even though its creator is within plan")
	}
	e.SetOverageBalance("proj_a", 1)
	if block, overage := e.CheckWithOverage(context.Background(), "proj_a"); block != nil || !overage {
		t.Fatalf("funded live project served on its balance: block=%+v overage=%v", block, overage)
	}
	if _, pid, _ := e.registry.ResolveForUser(context.Background(), "proj_a"); pid != "" {
		t.Fatalf("live project has no plan, got %q", pid)
	}
}

func TestProject_TestModeNeverChainsToAnotherProject(t *testing.T) {
	e := syncTestEngine(nil)
	e.SetProject("proj_a", "proj_b", "test")
	if got := e.BillingIdentity("proj_a"); got != "proj_a" {
		t.Fatalf("a project can never be billed to another project, got %q", got)
	}
}

func TestProject_AudioAndRealtimeRefused(t *testing.T) {
	e := syncTestEngine(nil)
	e.SetOverageBalance("proj_a", 100)
	if e.CheckBlock("proj_a") == nil {
		t.Fatal("CheckBlock-only paths (audio, realtime) must refuse a project identity")
	}
}

func TestProject_OtherIdentitiesUnchanged(t *testing.T) {
	e := syncTestEngine(&Definition{TokensTotal: &Metric{PerCycle: &Rule{Limit: 1000}}})
	if e.CheckBlock("u1") != nil {
		t.Fatal("a regular user must not be blocked by the project rule")
	}
	if block, overage := e.CheckWithOverage(context.Background(), "u1"); block != nil || overage {
		t.Fatalf("regular user within plan: block=%+v overage=%v", block, overage)
	}
	for _, id := range []string{"u1", "eu_123", "3f2a9c1e5b7d4e8a9c217d4e5f6a8b90", "project-x", "prj_a"} {
		if IsProjectIdentity(id) {
			t.Errorf("%q wrongly treated as a project identity", id)
		}
	}
}
