package server

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
)

// What a client actually receives when it joins a session. Two bugs lived on
// this path — a cold gateway catalogue reporting an empty context, and a
// missing window ending the function in silence — and neither was covered.
func joinBridge(t *testing.T, window int, warm func(userID, model string) bool) (*SocketIOBridge, *sessionstore.Bus, func()) {
	t.Helper()
	bridge, bus, _, _, cleanup := setupBridge(t)
	bridge.BrainFor = func(string) schema.Brain {
		return schema.Brain{Provider: "openai", Model: "some-gateway-model"}
	}
	bridge.SessionWindowBrain = func(sessionstore.SessionSnapshot) schema.Brain {
		b := schema.Brain{Provider: "openai", Model: "some-gateway-model"}
		if window > 0 {
			b.Context = &schema.ContextConfig{MaxTokens: window}
		}
		return b
	}
	bridge.WarmModelWindow = warm
	bridge.log = slog.New(slog.NewTextHandler(testWriter{t: t}, nil))
	return bridge, bus, cleanup
}

func seedSession(t *testing.T, bus *sessionstore.Bus, sid string, tokens int) {
	t.Helper()
	if _, err := bus.Append(context.Background(), sessionstore.Event{
		Type:      sessionstore.EventSessionStarted,
		SessionID: sid,
		AppID:     "app-1",
		UserID:    "user-X",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := bus.Append(context.Background(), sessionstore.Event{
		Type:      sessionstore.EventContextTokens,
		SessionID: sid,
		AppID:     "app-1",
		UserID:    "user-X",
		CtxTokens: &sessionstore.ContextTokensPayload{
			Total: tokens, System: 1_000, Tools: 2_000, Messages: tokens - 3_000,
			Source: sessionstore.TokenSourceExact,
		},
	}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 2*time.Second, func() bool {
		st, err := bus.State(sid)
		return err == nil && st != nil && st.Snapshot().ContextTokens == tokens
	})
}

func ctxEmit(t *testing.T, c *fakeClient) *sessionstore.ContextTokensPayload {
	t.Helper()
	for _, e := range c.recordedEmits() {
		env, ok := e.Data.(sessionstore.SocketEnvelope)
		if !ok || env.Type != string(sessionstore.EventContextTokens) {
			continue
		}
		if p, ok := env.Payload.(*sessionstore.ContextTokensPayload); ok {
			return p
		}
	}
	return nil
}

func TestEmitContextOnJoin_ColdCatalogueStillTellsTheClient(t *testing.T) {
	bridge, bus, cleanup := joinBridge(t, 0, nil)
	defer cleanup()
	seedSession(t, bus, "sess-cold", 120_000)

	c := newFakeClient("c1", nil)
	bridge.emitContextOnJoin(c, "user-X", "sess-cold", "app-1")

	p := ctxEmit(t, c)
	if p == nil {
		t.Fatal("joining told the client nothing: the gauge stays at zero on a full session")
	}
	if p.Total != 120_000 {
		t.Fatalf("token total lost: got %d", p.Total)
	}
	if p.WindowKnown {
		t.Fatal("a window nobody resolved must not be reported as known")
	}
}

func TestEmitContextOnJoin_WarmsTheCatalogueThenResolves(t *testing.T) {
	warmed := 0
	// The window appears only once the warm has run, as a real catalogue does.
	window := 0
	bridge, bus, cleanup := joinBridge(t, 0, func(userID, model string) bool {
		warmed++
		if userID != "user-X" || model != "some-gateway-model" {
			t.Errorf("warm called with %q / %q", userID, model)
		}
		window = 200_000
		return true
	})
	defer cleanup()
	bridge.SessionWindowBrain = func(sessionstore.SessionSnapshot) schema.Brain {
		b := schema.Brain{Provider: "openai", Model: "some-gateway-model"}
		if window > 0 {
			b.Context = &schema.ContextConfig{MaxTokens: window}
		}
		return b
	}
	seedSession(t, bus, "sess-warm", 50_000)

	c := newFakeClient("c2", nil)
	bridge.emitContextOnJoin(c, "user-X", "sess-warm", "app-1")

	if warmed != 1 {
		t.Fatalf("catalogue warm attempts: got %d, want exactly 1", warmed)
	}
	p := ctxEmit(t, c)
	if p == nil {
		t.Fatal("no context emitted after a successful warm")
	}
	if !p.WindowKnown || p.Window != 200_000 {
		t.Fatalf("window not resolved after warming: known=%v window=%d", p.WindowKnown, p.Window)
	}
}

func TestEmitContextOnJoin_KnownWindowDoesNotCallTheGateway(t *testing.T) {
	warmed := 0
	bridge, bus, cleanup := joinBridge(t, 200_000, func(string, string) bool {
		warmed++
		return true
	})
	defer cleanup()
	seedSession(t, bus, "sess-hot", 50_000)

	c := newFakeClient("c3", nil)
	bridge.emitContextOnJoin(c, "user-X", "sess-hot", "app-1")

	if warmed != 0 {
		t.Fatalf("a known window must not reach for the gateway: %d call(s)", warmed)
	}
	p := ctxEmit(t, c)
	if p == nil || !p.WindowKnown || p.Window != 200_000 {
		t.Fatalf("unexpected payload: %+v", p)
	}
	if p.Source != sessionstore.TokenSourceExact {
		t.Fatalf("buckets present, so the aggregate was counted: got source %q", p.Source)
	}
}

func TestEmitContextOnJoin_EmptySessionStaysSilent(t *testing.T) {
	bridge, bus, cleanup := joinBridge(t, 0, nil)
	defer cleanup()
	if _, err := bus.Append(context.Background(), sessionstore.Event{
		Type: sessionstore.EventSessionStarted, SessionID: "sess-empty",
		AppID: "app-1", UserID: "user-X",
	}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 2*time.Second, func() bool {
		st, err := bus.State("sess-empty")
		return err == nil && st != nil
	})

	c := newFakeClient("c4", nil)
	bridge.emitContextOnJoin(c, "user-X", "sess-empty", "app-1")

	if p := ctxEmit(t, c); p != nil {
		t.Fatalf("nothing used and no window: there is nothing to say, got %+v", p)
	}
}
