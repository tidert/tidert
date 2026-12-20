package quota

import (
	"context"
	"testing"
)

func TestPrepaidOnly_RequiresFundedWalletFromFirstRequest(t *testing.T) {
	tr := true
	e := syncTestEngine(&Definition{PrepaidOnly: &tr})

	block, overage, _ := e.Admit(context.Background(), "u1")
	if block == nil || overage {
		t.Fatalf("empty wallet on prepaid_only plan must block first request: block=%+v overage=%v", block, overage)
	}
	if block.Reason != "wallet_empty" {
		t.Fatalf("reason=%q, want wallet_empty", block.Reason)
	}

	e.SetOverageBalance("u1", 2.00)
	block, overage, release := e.Admit(context.Background(), "u1")
	if block != nil || !overage {
		t.Fatalf("funded wallet must admit in overage mode: block=%+v overage=%v", block, overage)
	}
	release()

	e.SetOverageBalance("u1", 0)
	block, overage, _ = e.Admit(context.Background(), "u1")
	if block == nil || overage || block.Reason != "wallet_empty" {
		t.Fatalf("drained wallet must re-block: block=%+v overage=%v", block, overage)
	}
}

func TestMerge_PrepaidOnlyOverride(t *testing.T) {
	tr, fa := true, false
	base := &Definition{PrepaidOnly: &tr}
	got := mergeDefs(base, &Definition{PrepaidOnly: &fa})
	if got.PrepaidOnly == nil || *got.PrepaidOnly {
		t.Fatalf("expected override to disable prepaid_only, got %+v", got.PrepaidOnly)
	}
}

func TestPrepaidOnly_ASmallWalletRunsAFewRequestsAtOnceAndAFundedOneAnyNumber(t *testing.T) {
	tr := true
	ctx := context.Background()
	e := syncTestEngine(&Definition{PrepaidOnly: &tr})

	e.SetOverageBalance("u1", 2)
	var release func()
	for i := 0; i < smallWalletParallel; i++ {
		block, _, done := e.Admit(ctx, "u1")
		if block != nil {
			t.Fatalf("request %d refused: %+v", i+1, block)
		}
		release = done
	}
	if block, _, _ := e.Admit(ctx, "u1"); block == nil || block.Reason != "wallet_in_use" {
		t.Fatalf("one request too many must wait its turn, got %+v", block)
	}
	release()
	release()
	if block, _, _ := e.Admit(ctx, "u1"); block != nil {
		t.Fatalf("a finished request frees its place: %+v", block)
	}
	if block, _, _ := e.Admit(ctx, "u1"); block == nil {
		t.Fatal("a release called twice must free one place only")
	}
	e.SetOverageBalance("u1", smallWalletUSD)
	if block, _, _ := e.Admit(ctx, "u1"); block != nil {
		t.Fatalf("topping up lifts the limit at once: %+v", block)
	}

	e = syncTestEngine(&Definition{PrepaidOnly: &tr})
	e.SetOverageBalance("u1", smallWalletUSD)
	for i := 0; i < 500; i++ {
		if block, _, _ := e.Admit(ctx, "u1"); block != nil {
			t.Fatalf("a funded wallet is never limited, request %d: %+v", i+1, block)
		}
	}
}
