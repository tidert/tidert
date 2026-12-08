package ctxinject

import (
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
)

// The host app (an embed) declared context about the current visitor/page/state;
// the agent must receive it as a rendered section.
func TestClientContext_RendersVisitorPageData(t *testing.T) {
	d := Data{Client: map[string]any{
		"user": map[string]any{"name": "Awa", "email": "awa@acme.com"},
		"page": map[string]any{"title": "Facturation", "url": "https://acme.com/billing"},
		"data": map[string]any{"plan": "Pro", "unpaid": "2"},
	}}
	out := Render([]schema.ContextSection{{Builtin: "client_context"}}, d)
	for _, want := range []string{
		"Awa", "awa@acme.com", "Facturation", "https://acme.com/billing", "plan=Pro", "unpaid=2",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("client_context should contain %q; got:\n%s", want, out)
		}
	}
	// The prompt must warn the agent this is self-declared (not verified identity).
	if !strings.Contains(strings.ToLower(out), "self-declared") {
		t.Fatalf("client_context must warn it is self-declared; got:\n%s", out)
	}
}

// No host context (every non-embed session) → renders nothing, so it costs the
// prompt nothing there.
func TestClientContext_EmptyRendersNothing(t *testing.T) {
	if out := Render([]schema.ContextSection{{Builtin: "client_context"}}, Data{}); strings.TrimSpace(out) != "" {
		t.Fatalf("empty client should render nothing; got: %q", out)
	}
	if got := biClient(Data{Client: map[string]any{}}); got != "" {
		t.Fatalf("biClient on empty map should be \"\"; got: %q", got)
	}
}

// {{client.user.email}} style placeholders must resolve too (app authors can
// reference the client bag directly in their own context sections).
func TestClientContext_PlaceholderResolves(t *testing.T) {
	d := Data{Client: map[string]any{"user": map[string]any{"email": "awa@acme.com"}}}
	out := Render([]schema.ContextSection{{Template: "Reply to {{client.user.email}}."}}, d)
	if !strings.Contains(out, "awa@acme.com") {
		t.Fatalf("placeholder {{client.user.email}} should resolve; got:\n%s", out)
	}
}
