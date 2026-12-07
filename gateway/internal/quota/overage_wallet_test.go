package quota

import (
	"context"
	"testing"
	"time"
)

// These tests pin the per-cycle subscription budget AND the USD overage wallet:
//   * per_cycle still blocks exactly as before when there is no wallet
//     (regression guard for paying users),
//   * cash is consumed ONLY after the plan limit (priority),
//   * the wallet lifts the block while it has balance, re-blocks at $0,
//   * the wallet survives a cycle reset (persists until exhausted),
//   * a zero wallet is byte-for-byte the legacy behaviour (no regression).
// All run against syncTestEngine (no DB): the wallet mirror is seeded in RAM,
// exactly what the hot path reads.

// ── Regression: per_cycle blocks without a wallet ───────────────────────────

func TestPerCycle_BlocksWithoutWallet(t *testing.T) {
	e := syncTestEngine(&Definition{
		TokensTotal: &Metric{PerCycle: &Rule{Limit: 1000}},
	})
	e.Record("u1", []Increment{{Metric: "tokens_total", Delta: 1000}})

	block, overage := e.CheckWithOverage(context.Background(), "u1")
	if block == nil {
		t.Fatal("per_cycle at limit with no wallet must block")
	}
	if overage {
		t.Fatal("overage mode must be false with no wallet")
	}
	if block.Metric != "tokens_total" || block.Window != "per_cycle" {
		t.Fatalf("unexpected block %+v", block)
	}
	// per_cycle is a non-rolling subscription budget: its block stays until the
	// billing layer resets it (far-future expiry), never a calendar rollover.
	if block.BlockedUntil.Year() < 2900 {
		t.Fatalf("per_cycle block should be sticky to a far-future reset, got %v", block.BlockedUntil)
	}
	// And it must be sticky (fast path next request).
	if e.CheckBlock("u1") == nil {
		t.Fatal("per_cycle breach must persist a sticky block")
	}
}

func TestPerCycle_UnderLimitPasses(t *testing.T) {
	e := syncTestEngine(&Definition{
		TokensTotal: &Metric{PerCycle: &Rule{Limit: 1000}},
	})
	e.Record("u1", []Increment{{Metric: "tokens_total", Delta: 999}})
	if block, ov := e.CheckWithOverage(context.Background(), "u1"); block != nil || ov {
		t.Fatalf("under per_cycle limit must pass cleanly, got block=%+v overage=%v", block, ov)
	}
}

// ── Wallet lifts the per_cycle block while it has balance ────────────────────

func TestPerCycle_WalletCovers_NoBlock(t *testing.T) {
	e := syncTestEngine(&Definition{
		TokensTotal: &Metric{PerCycle: &Rule{Limit: 1000}},
	})
	e.Record("u1", []Increment{{Metric: "tokens_total", Delta: 1000}}) // at the cycle cap
	e.SetOverageBalance("u1", 5.0)                                     // $5 cash on top

	block, overage := e.CheckWithOverage(context.Background(), "u1")
	if block != nil {
		t.Fatalf("wallet with balance must lift the per_cycle block, got %+v", block)
	}
	if !overage {
		t.Fatal("request served past the plan must be flagged overage so the recorder debits")
	}
	// CRITICAL: no sticky block may be set while the wallet covers — otherwise
	// the block would linger after the wallet refills / the cycle resets.
	if e.CheckBlock("u1") != nil {
		t.Fatal("no sticky block must be set while the wallet is covering")
	}
}

// ── A wallet funded AFTER a sticky block was set must lift that block ────────
// Regression for the production bug: the day/week breach set a sticky block
// while the wallet was empty; a later top-up ($1.10) left the user blocked
// because CheckWithOverage returned the sticky block before consulting the
// wallet. The wallet must win over a stale sticky block.
func TestWallet_FundedAfterStickyBlock_LiftsIt(t *testing.T) {
	e := syncTestEngine(&Definition{
		TokensTotal: &Metric{PerCycle: &Rule{Limit: 1000}},
	})
	e.Record("u1", []Increment{{Metric: "tokens_total", Delta: 1000}}) // breach, no wallet

	// 1) No wallet → sticky block is set.
	if block, ov := e.CheckWithOverage(context.Background(), "u1"); block == nil || ov {
		t.Fatalf("no wallet at limit must block, got block=%+v overage=%v", block, ov)
	}
	if e.CheckBlock("u1") == nil {
		t.Fatal("a sticky block must exist after the breach")
	}

	// 2) User tops up AFTER the block exists → must serve on the wallet now.
	e.SetOverageBalance("u1", 1.10)
	block, overage := e.CheckWithOverage(context.Background(), "u1")
	if block != nil {
		t.Fatalf("a funded wallet must lift the stale sticky block, still blocked: %+v", block)
	}
	if !overage {
		t.Fatal("must be flagged overage so the wallet is debited")
	}

	// 3) Wallet empties → the block reasserts on the next request.
	e.SetOverageBalance("u1", 0)
	if block, ov := e.CheckWithOverage(context.Background(), "u1"); block == nil || ov {
		t.Fatalf("empty wallet must re-block, got block=%+v overage=%v", block, ov)
	}
}

// ── Priority: plan is consumed FIRST; cash is untouched under the plan ───────

func TestWallet_PriorityPlanFirst(t *testing.T) {
	e := syncTestEngine(&Definition{
		TokensTotal: &Metric{PerCycle: &Rule{Limit: 1000}},
	})
	e.Record("u1", []Increment{{Metric: "tokens_total", Delta: 999}}) // still under the plan
	e.SetOverageBalance("u1", 5.0)

	block, overage := e.CheckWithOverage(context.Background(), "u1")
	if block != nil {
		t.Fatalf("under plan must pass, got %+v", block)
	}
	if overage {
		t.Fatal("under plan the wallet must NOT be touched (overage must be false)")
	}
	if got := e.overageBalance("u1"); got != 5.0 {
		t.Fatalf("wallet must be untouched under plan, got %v", got)
	}
}

// ── Wallet drains by real cost, then re-blocks at $0 ─────────────────────────

func TestWallet_DrainsThenReblocks(t *testing.T) {
	e := syncTestEngine(&Definition{
		TokensTotal: &Metric{PerCycle: &Rule{Limit: 1000}},
	})
	e.Record("u1", []Increment{{Metric: "tokens_total", Delta: 1000}})
	e.SetOverageBalance("u1", 1.0) // $1 of cash

	// Covered while balance > 0.
	if block, ov := e.CheckWithOverage(context.Background(), "u1"); block != nil || !ov {
		t.Fatalf("expected overage coverage, got block=%+v overage=%v", block, ov)
	}
	// Drain the wallet (RAM debit, as the recorder does).
	if bal := e.DebitOverageRAM("u1", 0.6); bal <= 0 {
		t.Fatalf("expected balance remaining after partial debit, got %v", bal)
	}
	if block, ov := e.CheckWithOverage(context.Background(), "u1"); block != nil || !ov {
		t.Fatalf("still covered with $0.40 left, got block=%+v overage=%v", block, ov)
	}
	// Spend the rest → wallet empty.
	if bal := e.DebitOverageRAM("u1", 0.4); bal != 0 {
		t.Fatalf("expected empty wallet, got %v", bal)
	}
	// Now the plan block returns — cleanly, on per_cycle.
	block, overage := e.CheckWithOverage(context.Background(), "u1")
	if block == nil {
		t.Fatal("empty wallet + plan breached must block again")
	}
	if overage {
		t.Fatal("overage must be false once the wallet is empty")
	}
	if block.Window != "per_cycle" {
		t.Fatalf("expected per_cycle block, got %+v", block)
	}
}

func TestDebitOverageRAM_FloorsAtZero(t *testing.T) {
	e := syncTestEngine(&Definition{})
	e.SetOverageBalance("u1", 0.30)
	if bal := e.DebitOverageRAM("u1", 999); bal != 0 {
		t.Fatalf("debit beyond balance must floor at 0, got %v", bal)
	}
	// Entry is dropped so the map stays small and the gate sees zero.
	if got := e.overageBalance("u1"); got != 0 {
		t.Fatalf("emptied wallet must read 0, got %v", got)
	}
}

// ── Persistence: the wallet survives a cycle reset (until exhausted) ─────────

func TestWallet_PersistsAcrossCycleReset(t *testing.T) {
	e := syncTestEngine(&Definition{
		TokensTotal: &Metric{PerCycle: &Rule{Limit: 1000}},
	})
	e.Record("u1", []Increment{{Metric: "tokens_total", Delta: 1000}})
	e.SetOverageBalance("u1", 3.5)

	// A renewal / plan-change funnels through ResetUser (RAM side of
	// ResetUserQuota). It must zero counters + block but NEVER the wallet.
	e.ResetUser("u1")

	if got := e.overageBalance("u1"); got != 3.5 {
		t.Fatalf("wallet must persist across a cycle reset, got %v (want 3.5)", got)
	}
	// Counters were cleared, so the user is back under plan → no block, and the
	// wallet is NOT touched (plan-first).
	block, overage := e.CheckWithOverage(context.Background(), "u1")
	if block != nil || overage {
		t.Fatalf("after reset the user is under plan again, got block=%+v overage=%v", block, overage)
	}
	if got := e.overageBalance("u1"); got != 3.5 {
		t.Fatalf("wallet must stay full while under plan, got %v", got)
	}
}

// ── No regression: a zero wallet behaves exactly like before ────────────────

func TestWallet_ZeroBalanceIdenticalToLegacy(t *testing.T) {
	for _, win := range []struct {
		name string
		set  func(*Definition)
	}{
		{"per_day", func(d *Definition) { d.TokensTotal = &Metric{PerDay: &Rule{Limit: 100}} }},
		{"per_week", func(d *Definition) { d.Requests = &Metric{PerWeek: &Rule{Limit: 10}} }},
		{"per_cycle", func(d *Definition) { d.CostUSD = &Metric{PerCycle: &Rule{Limit: 5}} }},
	} {
		def := &Definition{}
		win.set(def)
		e := syncTestEngine(def)
		// Push each enforced metric to its cap.
		e.Record("u1", []Increment{
			{Metric: "tokens_total", Delta: 100},
			{Metric: "requests", Delta: 10},
			{Metric: "cost_usd", Delta: 5},
		})
		// Wallet is 0 (never set) → must block, overage false, exactly as legacy.
		block, overage := e.CheckWithOverage(context.Background(), "u1")
		if block == nil {
			t.Fatalf("[%s] zero wallet must block at limit", win.name)
		}
		if overage {
			t.Fatalf("[%s] zero wallet must never enter overage mode", win.name)
		}
	}
}

// ── The wallet covers whichever window binds first (day as well as cycle) ────

func TestWallet_CoversFirstBindingWindow(t *testing.T) {
	// Both a daily and a cycle cap; the daily one binds first.
	e := syncTestEngine(&Definition{
		TokensTotal: &Metric{
			PerDay:   &Rule{Limit: 100},
			PerCycle: &Rule{Limit: 100000},
		},
	})
	e.Record("u1", []Increment{{Metric: "tokens_total", Delta: 100}}) // hits per_day
	e.SetOverageBalance("u1", 2.0)

	block, overage := e.CheckWithOverage(context.Background(), "u1")
	if block != nil {
		t.Fatalf("wallet must cover the first binding (per_day) window, got %+v", block)
	}
	if !overage {
		t.Fatal("hitting per_day past the plan must engage the wallet")
	}
}

// ── LoadOverage seeds only non-zero balances (small map on the hot path) ─────

func TestLoadOverage_KeepsOnlyPositive(t *testing.T) {
	e := syncTestEngine(&Definition{})
	e.LoadOverage(map[string]float64{"a": 10, "b": 0, "c": -1, "d": 2.5})
	if e.overageBalance("a") != 10 || e.overageBalance("d") != 2.5 {
		t.Fatal("positive balances must be kept")
	}
	if e.overageBalance("b") != 0 || e.overageBalance("c") != 0 {
		t.Fatal("zero / negative balances must not be mirrored")
	}
}

// Guard: ChargeOverage with a nil pool (unit context) must not panic and must
// still apply the immediate RAM decrement.
func TestChargeOverage_NilPoolSafe(t *testing.T) {
	e := syncTestEngine(&Definition{})
	e.SetOverageBalance("u1", 1.0)
	done := make(chan struct{})
	go func() { defer close(done); e.ChargeOverage("u1", 0.25) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("ChargeOverage hung")
	}
	if got := e.overageBalance("u1"); got != 0.75 {
		t.Fatalf("RAM debit must apply even with nil pool, got %v", got)
	}
}
