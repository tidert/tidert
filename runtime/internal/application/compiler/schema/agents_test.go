package schema

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestDelegateTo_BareStringForm(t *testing.T) {
	var a Agent
	if err := yaml.Unmarshal([]byte(`
id: main
delegate_to:
  - billing_agent
  - support_agent
`), &a); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got := a.DelegateIDs(); len(got) != 2 || got[0] != "billing_agent" || got[1] != "support_agent" {
		t.Fatalf("DelegateIDs = %v", got)
	}
	if a.DelegateTo[0].Instructions != "" {
		t.Errorf("bare form must not carry instructions: %+v", a.DelegateTo[0])
	}
}

func TestDelegateTo_ObjectFormWithInstructions(t *testing.T) {
	var a Agent
	if err := yaml.Unmarshal([]byte(`
id: main
delegate_to:
  - id: billing_agent
    instructions: Delegate here whenever the question mentions invoices or payments.
  - support_agent
`), &a); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(a.DelegateTo) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(a.DelegateTo))
	}
	if a.DelegateTo[0].ID != "billing_agent" || a.DelegateTo[0].Instructions == "" {
		t.Errorf("object form not parsed: %+v", a.DelegateTo[0])
	}
	if a.DelegateTo[1].ID != "support_agent" || a.DelegateTo[1].Instructions != "" {
		t.Errorf("mixed bare entry not parsed: %+v", a.DelegateTo[1])
	}
	if got := a.DelegateIDs(); len(got) != 2 || got[0] != "billing_agent" || got[1] != "support_agent" {
		t.Fatalf("DelegateIDs = %v", got)
	}
}

func TestDelegateTo_MissingIDRejected(t *testing.T) {
	var a Agent
	err := yaml.Unmarshal([]byte(`
id: main
delegate_to:
  - instructions: no id here
`), &a)
	if err == nil {
		t.Fatal("expected error for delegate_to entry without id")
	}
}

func TestDelegateTo_MarshalRoundTrip(t *testing.T) {
	a := Agent{
		ID: "main",
		DelegateTo: []DelegateTarget{
			{ID: "support_agent"},
			{ID: "billing_agent", Instructions: "Delegate here for billing questions."},
		},
	}
	out, err := yaml.Marshal(&a)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	text := string(out)
	// Plain id stays a bare scalar (no drift for the 99% of apps with no
	// instructions); only the instructioned entry becomes a mapping.
	if !strings.Contains(text, "- support_agent\n") {
		t.Errorf("bare entry should round-trip as a scalar, got:\n%s", text)
	}
	if !strings.Contains(text, "id: billing_agent") || !strings.Contains(text, "instructions:") {
		t.Errorf("instructioned entry should round-trip as a mapping, got:\n%s", text)
	}

	var reparsed Agent
	if err := yaml.Unmarshal(out, &reparsed); err != nil {
		t.Fatalf("reparse: %v", err)
	}
	if got := reparsed.DelegateIDs(); len(got) != 2 || got[0] != "support_agent" || got[1] != "billing_agent" {
		t.Fatalf("round-trip DelegateIDs = %v", got)
	}
	if reparsed.DelegateTo[1].Instructions != "Delegate here for billing questions." {
		t.Errorf("instructions lost on round-trip: %+v", reparsed.DelegateTo[1])
	}
}
