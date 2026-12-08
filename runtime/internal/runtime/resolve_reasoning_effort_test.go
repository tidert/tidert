package runtime

import (
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

type fakeSessionAccess struct {
	SessionAccess
	state *sessionstore.SessionState
}

func (f *fakeSessionAccess) State(string) (*sessionstore.SessionState, error) { return f.state, nil }

// Reproduces the reasoning_effort finding: the wire-level plumbing
// (ChatRequest.ReasoningEffort -> bifrost ExtraParams) already worked, but
// there was no static Brain field feeding it - only a live per-session
// override, set through the chat UI, existed. resolveReasoningEffort adds
// that default while keeping the live override authoritative when set.
func TestResolveReasoningEffort_SessionOverrideWinsOverBrainDefault(t *testing.T) {
	st := sessionstore.NewSessionState("s1")
	st.EffortOverrides = map[string]string{"main": "high"}
	e := &Engine{Sessions: &fakeSessionAccess{state: st}}

	got := e.resolveReasoningEffort("s1", "main", "low")
	if got != "high" {
		t.Errorf("resolveReasoningEffort = %q, want %q (session override must win)", got, "high")
	}
}

func TestResolveReasoningEffort_FallsBackToBrainDefault(t *testing.T) {
	st := sessionstore.NewSessionState("s1")
	e := &Engine{Sessions: &fakeSessionAccess{state: st}}

	got := e.resolveReasoningEffort("s1", "main", "low")
	if got != "low" {
		t.Errorf("resolveReasoningEffort = %q, want %q (brain default when no session override)", got, "low")
	}
}
