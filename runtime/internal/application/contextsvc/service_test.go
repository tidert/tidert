package contextsvc

import (
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
)

func TestResolve_BudgetPressureAndRemaining(t *testing.T) {
	snap := sessionstore.SessionSnapshot{ContextTokens: 6000}
	brain := schema.Brain{
		Provider: "openai", Model: "gpt-4o",
		Context: &schema.ContextConfig{MaxTokens: 10000, OutputReserved: 2000},
	}
	cs := Resolve(snap, brain)

	if cs.Window != 10000 {
		t.Errorf("window = %d, want 10000", cs.Window)
	}
	if cs.MaxTokens != 8000 {
		t.Errorf("max (usable input) = %d, want 8000", cs.MaxTokens)
	}
	if cs.TokensUsed != 6000 || !cs.HasAnchor {
		t.Errorf("occupancy = %d hasAnchor=%v, want 6000/true", cs.TokensUsed, cs.HasAnchor)
	}
	if cs.Pressure != 0.75 {
		t.Errorf("pressure = %v, want 0.75", cs.Pressure)
	}
	if cs.Remaining != 2000 {
		t.Errorf("remaining = %d, want 2000", cs.Remaining)
	}
}

func TestResolve_KnownModelWithoutWindowIsUnknown(t *testing.T) {
	cs := Resolve(sessionstore.SessionSnapshot{ContextTokens: 1000},
		schema.Brain{Provider: "anthropic", Model: "claude-3-5-sonnet"})
	if cs.Window != 0 || cs.WindowKnown {
		t.Fatalf("known model without gateway/yaml/session window must be unknown, got window=%d known=%v",
			cs.Window, cs.WindowKnown)
	}
	if cs.MaxTokens != 0 {
		t.Errorf("usable limit must be 0 when window unknown, got %d", cs.MaxTokens)
	}
	if cs.OutputReserved != DefaultOutputReserved {
		t.Errorf("reserve = %d, want default %d", cs.OutputReserved, DefaultOutputReserved)
	}
}

func TestPickWindow_OrderAndNoDefaultWhenModelKnown(t *testing.T) {
	if got := PickWindow("m", 0, 0, 0, 0); got != 0 {
		t.Fatalf("model known + no sources → 0, got %d", got)
	}
	if got := PickWindow("", 0, 0, 0, 0); got != 32768 {
		t.Fatalf("anonymous → DefaultContextWindow, got %d", got)
	}
	// Gateway is authoritative and wins over a (possibly stale/mis-frozen)
	// session entry window.
	if got := PickWindow("m", 111, 222, 333, 444); got != 222 {
		t.Fatalf("gateway wins over entry, got %d", got)
	}
	// Entry is the fallback when the gateway doesn't know the model (BYOK/local).
	if got := PickWindow("m", 111, 0, 333, 444); got != 111 {
		t.Fatalf("entry wins when gateway muet, got %d", got)
	}
	if got := PickWindow("m", 0, 222, 333, 444); got != 222 {
		t.Fatalf("gateway wins, got %d", got)
	}
	if got := PickWindow("m", 0, 0, 333, 444); got != 333 {
		t.Fatalf("brain wins, got %d", got)
	}
	if got := PickWindow("m", 0, 0, 0, 444); got != 444 {
		t.Fatalf("runtime wins, got %d", got)
	}
}

func TestResolve_GatewayAndEntryBeatDefault(t *testing.T) {
	snap := sessionstore.SessionSnapshot{EntryModelWindow: 262144, ContextTokens: 1000}
	brain := schema.Brain{Provider: "openai", Model: "deepseek-v4-flash"}
	cs := ResolveWithRuntimeAndGateway(snap, brain, 0, 0)
	if cs.Window != 262144 || !cs.WindowKnown {
		t.Fatalf("entry window: got %+v", cs)
	}
	cs2 := ResolveWithRuntimeAndGateway(sessionstore.SessionSnapshot{}, brain, 0, 128000)
	if cs2.Window != 128000 {
		t.Fatalf("gateway window: got %d", cs2.Window)
	}
}

func TestResolve_NoAnchorIsZeroNotEmpty(t *testing.T) {
	cs := Resolve(sessionstore.SessionSnapshot{}, schema.Brain{Provider: "openai", Model: "gpt-4o"})
	if cs.HasAnchor {
		t.Error("no usage yet → HasAnchor must be false")
	}
	if cs.TokensUsed != 0 || cs.Pressure != 0 {
		t.Errorf("no anchor → used/pressure must be 0, got %d/%v", cs.TokensUsed, cs.Pressure)
	}
}

func TestResolve_CarriesCompactionView(t *testing.T) {
	snap := sessionstore.SessionSnapshot{
		ContextTokens:      500,
		CompactionInflight: true,
		ContextCompaction:  &sessionstore.ContextCompactionState{CutoffSeq: 42, Strategy: "summarize"},
	}
	cs := Resolve(snap, schema.Brain{Provider: "openai", Model: "gpt-4o"})
	if cs.CutoffSeq != 42 || cs.Strategy != "summarize" || !cs.CompactionInflight {
		t.Errorf("compaction view not carried: %+v", cs)
	}
}

func TestResolve_IsolationBetweenSessions(t *testing.T) {
	brain := schema.Brain{Provider: "openai", Model: "gpt-4o", Context: &schema.ContextConfig{MaxTokens: 10000, OutputReserved: 0}}
	a := Resolve(sessionstore.SessionSnapshot{SessionID: "A", ContextTokens: 9000}, brain)
	b := Resolve(sessionstore.SessionSnapshot{SessionID: "B", ContextTokens: 10}, brain)
	if a.TokensUsed == b.TokensUsed {
		t.Fatal("sessions must not share occupancy")
	}
	if !(a.Pressure > 0.9) || !(b.Pressure < 0.01) {
		t.Errorf("isolation broken: A.pressure=%v B.pressure=%v", a.Pressure, b.Pressure)
	}
}

func BenchmarkResolve_O1VsSessionSize(b *testing.B) {
	brain := schema.Brain{Provider: "openai", Model: "gpt-4o", Context: &schema.ContextConfig{MaxTokens: 128000}}
	mk := func(n int) sessionstore.SessionSnapshot {
		msgs := make([]sessionstore.Message, n)
		for i := range msgs {
			msgs[i] = sessionstore.Message{Role: "user", Content: "some message body text here"}
		}
		return sessionstore.SessionSnapshot{ContextTokens: 50000, Messages: msgs}
	}
	small, big := mk(10), mk(100000)

	b.Run("10msgs", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			_ = Resolve(small, brain)
		}
	})
	b.Run("100000msgs", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			_ = Resolve(big, brain)
		}
	})
}

func TestADeclaredMaxTokensCapsTheModelsWindow(t *testing.T) {
	if got := PickWindow("openai/gpt-6-luna", 0, 1_050_000, 256_000, 0); got != 256_000 {
		t.Fatalf("an agent's max_tokens of 256k over a 1.05M window: got %d", got)
	}
	if got := PickWindow("m", 0, 1_050_000, 0, 200_000); got != 200_000 {
		t.Fatalf("an app's max_tokens caps the window too: got %d", got)
	}
	if got := PickWindow("m", 128_000, 0, 256_000, 0); got != 128_000 {
		t.Fatalf("a budget larger than the model's window never lifts it: got %d", got)
	}
}
