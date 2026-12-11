package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/clientpage"
	"github.com/tidert/tidert/runtime/internal/domain/tool"
	"github.com/tidert/tidert/runtime/internal/infrastructure/pageview"
)

func newModule(t *testing.T, cfg map[string]any) *Module {
	t.Helper()
	m := New()
	if err := m.Init(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestManifestDeclaresWhatItCanDo(t *testing.T) {
	m := newModule(t, nil)
	man := m.Manifest()
	if man.ID != "browser" {
		t.Errorf("id = %q", man.ID)
	}
	names := map[string]bool{}
	for _, tl := range man.Tools {
		names[tl.Name] = true
	}
	for _, want := range []string{"open", "act", "read"} {
		if !names[want] {
			t.Errorf("missing tool %q", want)
		}
	}
	// Acting on someone's page can place an order or delete an account. The
	// runtime's own risk machinery has to know that, not just our guard.
	for _, tl := range man.Tools {
		if tl.Name == "act" && !tl.Irreversible {
			t.Error("act is not declared irreversible")
		}
	}
}

func TestGuardFollowsTheApp(t *testing.T) {
	// Une seule question ici : l'app peut-elle agir. Demander à quelqu'un
	// avant, c'est capabilities.approve, et c'est le démon qui s'en occupe.
	cases := map[string]any{
		"none": pageview.ReadOnly{},
		"NoNe": pageview.ReadOnly{},
		"free": pageview.AllowAll{},
		"":     pageview.AllowAll{},
	}
	for setting, want := range cases {
		m := newModule(t, map[string]any{"actions": setting})
		if got := m.guard(); !sameType(got, want) {
			t.Errorf("actions=%q gave %T, want %T", setting, got, want)
		}
	}
}

func sameType(a, b any) bool {
	return fmt.Sprintf("%T", a) == fmt.Sprintf("%T", b)
}

func TestUnknownActionIsRefusedWithTheFix(t *testing.T) {
	m := newModule(t, map[string]any{"actions": "free"})
	raw, _ := json.Marshal(actParams{Actions: []pageview.Action{{Do: "teleport", Ref: "e1"}}})
	res, _ := m.act(context.Background(), raw)
	if res.Success {
		t.Fatal("an unknown verb was accepted")
	}
	// The message has to name the verbs, or the model guesses again.
	if !strings.Contains(res.Error, "click") {
		t.Errorf("the refusal does not list what IS possible: %q", res.Error)
	}
}

func TestActingWithNoPageOpenSaysSo(t *testing.T) {
	m := newModule(t, map[string]any{"actions": "free"})
	raw, _ := json.Marshal(actParams{Actions: []pageview.Action{{Do: pageview.Click, Ref: "e1"}}})
	res, _ := m.act(context.Background(), raw)
	if res.Success {
		t.Fatal("acting on nothing succeeded")
	}
	if !strings.Contains(strings.ToLower(res.Error), "open") {
		t.Errorf("the error does not tell the agent to open a page first: %q", res.Error)
	}
}

func TestBudgetIsConfigurableAndDefaulted(t *testing.T) {
	if got := newModule(t, nil).budget(); got != pageview.DefaultBudget {
		t.Errorf("default budget = %d, want %d", got, pageview.DefaultBudget)
	}
	if got := newModule(t, map[string]any{"budget": 1234}).budget(); got != 1234 {
		t.Errorf("budget = %d, want 1234", got)
	}
}

func TestTheVisitorsPageWinsOverOurOwnBrowser(t *testing.T) {
	// Where there is a page the visitor already has open, that is the one to
	// drive: their session, their site, and they watch it happen. Our own
	// browser is the fallback for a chat inside TideRT with no host page.
	const sid = "sess-browser-test"
	defer clientpage.Detach(sid)

	ctx := tool.WithIdentity(context.Background(), tool.Identity{SessionID: sid})
	m := newModule(t, map[string]any{"actions": "free"})

	if _, ok := m.engineFor(ctx, false).(*driver); !ok {
		t.Error("with no page attached, the daemon's browser should be used")
	}

	cp := clientpage.NewDriver(silentTransport{}, sid, 50*time.Millisecond)
	clientpage.Attach(sid, cp)
	if got := m.engineFor(ctx, false); got != pageview.Engine(cp) {
		t.Errorf("with a page attached, got %T — the visitor's page must win", got)
	}
}

type silentTransport struct{}

func (silentTransport) Send(context.Context, string, clientpage.Request) error { return nil }

func TestEveryToolDeclaresARiskLevel(t *testing.T) {
	known := map[tool.RiskLevel]bool{tool.RiskLow: true, tool.RiskMedium: true, tool.RiskHigh: true}
	for _, tl := range newModule(t, nil).Manifest().Tools {
		if !known[tl.RiskLevel] {
			t.Errorf("%s has risk level %q: the policy refuses a tool it cannot rate, so the agent never gets it", tl.Name, tl.RiskLevel)
		}
	}
}
