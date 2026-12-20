package quota

import (
	"context"
	"math"
	"sync"
	"testing"
	"time"
)

func prepaidEngine(balance float64) *Engine {
	tr := true
	e := syncTestEngine(&Definition{PrepaidOnly: &tr})
	e.SetOverageBalance("u1", balance)
	return e
}

func admitHold(t testing.TB, e *Engine) *WalletHold {
	block, _, release := e.Admit(context.Background(), "u1")
	if block != nil {
		t.Fatalf("refused at the door: %+v", block)
	}
	h := e.PrepaidHold(context.Background(), "u1", release)
	if h == nil {
		t.Fatal("a prepaid plan must hold the cost")
	}
	return h
}

func TestWalletHold_ARequestTheWalletCannotPayNeverLeaves(t *testing.T) {
	e := prepaidEngine(0.15)
	h := admitHold(t, e)
	if _, got := h.reserve(31.5, 0.00018, 128_000, false); got != WalletTooLow {
		t.Fatalf("outcome %v, want WalletTooLow", got)
	}
	granted, got := h.reserve(0.01, 0.00018, 128_000, true)
	if got != Reserved || float64(granted)*0.00018 > 0.14 || granted < leastOutputTokens {
		t.Fatalf("the answer must be cut to what is left: %d %v", granted, got)
	}
}

func TestWalletHold_AFundedWalletIsLeftAlone(t *testing.T) {
	e := prepaidEngine(50)
	for i := 0; i < 300; i++ {
		granted, got := admitHold(t, e).reserve(0.01, 0.000002, 32_000, false)
		if got != Reserved || granted != 32_000 {
			t.Fatalf("request %d: %d %v", i+1, granted, got)
		}
	}
}

func TestWalletHold_ParallelRequestsNeverPassTheBalance(t *testing.T) {
	const balance, input, perToken = 1.53, 0.004, 0.00002
	e := prepaidEngine(balance)
	var wg sync.WaitGroup
	var mu sync.Mutex
	worst := 0.0
	for i := 0; i < 500; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			block, _, release := e.Admit(context.Background(), "u1")
			if block != nil {
				return
			}
			h := e.PrepaidHold(context.Background(), "u1", release)
			defer h.Release()
			granted, got := h.reserve(input, perToken, 128_000, false)
			if got != Reserved {
				return
			}
			cost := input + float64(granted)*perToken
			e.ChargeOverage("u1", cost)
			mu.Lock()
			worst += cost
			mu.Unlock()
		}()
	}
	wg.Wait()
	if worst > balance+1e-9 {
		t.Fatalf("$%.2f spent on a $%.2f wallet", worst, balance)
	}
}

func TestWalletHold_GivenBackOnlyOnceNothingIsLeftToCharge(t *testing.T) {
	e := prepaidEngine(10)
	h := admitHold(t, e)
	h.reserve(6, 0, 0, true)
	h.Retain()
	h.Release()
	if _, got := admitHold(t, e).reserve(6, 0, 0, true); got != WalletInUse {
		t.Fatalf("a request whose cost is still being counted keeps its hold: %v", got)
	}
	h.Release()
	if _, got := admitHold(t, e).reserve(6, 0, 0, true); got != Reserved {
		t.Fatalf("a finished request gives its hold back: %v", got)
	}
}

func TestWalletHold_ARequestWaitsForTheOneBeforeItInsteadOfFailing(t *testing.T) {
	e := prepaidEngine(10)
	first := admitHold(t, e)
	first.reserve(9.5, 0, 0, true)
	second := admitHold(t, e)
	time.AfterFunc(80*time.Millisecond, first.Release)
	if _, got := second.Reserve(context.Background(), 6, 0, 0, true); got != Reserved {
		t.Fatalf("outcome %v, want Reserved", got)
	}
}

func TestWalletHold_OtherPlansKeepTheirOwnRule(t *testing.T) {
	e := syncTestEngine(&Definition{Requests: &Metric{PerDay: &Rule{Limit: 5}}})
	if h := e.PrepaidHold(context.Background(), "u1", func() {}); h != nil {
		t.Fatal("only prepaid plans hold the full cost")
	}
	if e.PrepaidHold(context.Background(), "u1", nil) != nil || math.IsNaN(e.OverageBalance("u1")) {
		t.Fatal("unexpected hold")
	}
}
