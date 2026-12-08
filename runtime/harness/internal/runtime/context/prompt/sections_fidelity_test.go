package prompt_test

import (
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime/context/index"
	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime/context/prompt"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	domainmodule "github.com/fluxrt/fluxrt/runtime/internal/domain/module"
)

func boolp(b bool) *bool { return &b }

func TestAuthorityPreamble_PresentForAgent_AbsentForNil(t *testing.T) {
	s := prompt.AuthorityPreambleSection{}
	if out := s.Render(prompt.PromptContext{Agent: &schema.Agent{ID: "a"}}); !strings.Contains(out, "SUPERVISOR AUTHORITY") || !strings.Contains(out, "<fluxrt-protocol") {
		t.Errorf("preamble missing for real agent: %q", out)
	}
	if out := s.Render(prompt.PromptContext{}); out != "" {
		t.Errorf("preamble must be empty for nil agent, got %q", out)
	}
}

func TestCommunicate_PlanFirstGating(t *testing.T) {
	s := prompt.CommunicateSection{}
	on := s.Render(prompt.PromptContext{Agent: &schema.Agent{ID: "a"}})
	if !strings.Contains(on, "How to communicate") || !strings.Contains(on, `type="plan_first"`) {
		t.Errorf("plan_first default-on missing: %q", on)
	}
	if out := s.Render(prompt.PromptContext{Agent: &schema.Agent{ID: "a", PlanFirst: boolp(true)}}); out == "" {
		t.Errorf("plan_first=true should render")
	}
	if out := s.Render(prompt.PromptContext{Agent: &schema.Agent{ID: "a", PlanFirst: boolp(false)}}); out != "" {
		t.Errorf("plan_first=false should suppress, got %q", out)
	}
}

func TestModuleSections_PriorityOrderedAndTitled(t *testing.T) {
	s := prompt.ModuleSectionsSection{}
	out := s.Render(prompt.PromptContext{
		ModuleSections: []domainmodule.PromptSection{
			{Title: "Beta", Priority: 90, Content: "BETA_BODY"},
			{Title: "Alpha", Priority: 10, Content: "ALPHA_BODY"},
			{Title: "Empty", Priority: 5, Content: "   "},
		},
	})
	if !strings.Contains(out, "# Alpha\nALPHA_BODY") || !strings.Contains(out, "# Beta\nBETA_BODY") {
		t.Errorf("titled blocks missing: %q", out)
	}
	if strings.Index(out, "ALPHA_BODY") > strings.Index(out, "BETA_BODY") {
		t.Errorf("priority order broken (Alpha p10 must precede Beta p90): %q", out)
	}
	if strings.Contains(out, "Empty") {
		t.Errorf("empty-content section must be dropped: %q", out)
	}
	if got := s.Render(prompt.PromptContext{}); got != "" {
		t.Errorf("no module sections → empty, got %q", got)
	}
}

func TestAgentPool_InstructionsRenderedPerSpecialist(t *testing.T) {
	s := prompt.AgentPoolSection{}
	out := s.Render(prompt.PromptContext{
		Specialists: []prompt.SpecialistEntry{
			{ID: "billing_agent", Specialty: "billing", Instructions: "Delegate here for invoices or payments."},
			{ID: "support_agent"},
		},
	})
	if !strings.Contains(out, "- billing_agent — billing") {
		t.Errorf("specialty line missing: %q", out)
	}
	if !strings.Contains(out, "When to delegate here: Delegate here for invoices or payments.") {
		t.Errorf("per-target instructions missing: %q", out)
	}
	if !strings.Contains(out, "- support_agent\n") {
		t.Errorf("specialist without instructions still listed: %q", out)
	}
	if strings.Contains(out, "support_agent — ") {
		t.Errorf("no specialty/instructions must not fabricate a dash: %q", out)
	}
	if out := s.Render(prompt.PromptContext{}); out != "" {
		t.Errorf("no specialists → empty, got %q", out)
	}
}

func TestToolUsage_DynamicOverlayWins(t *testing.T) {
	idx := &index.ToolIndex{Tools: map[string]*index.IndexedTool{
		"m.withstatic": {FQN: "m.withstatic", ToolPrompt: "STATIC_X"},
		"m.noprompt":   {FQN: "m.noprompt"},
	}}
	s := prompt.ToolUsageSection{}
	out := s.Render(prompt.PromptContext{
		ToolIndex:          idx,
		DynamicToolPrompts: map[string]string{"m.withstatic": "DYNAMIC_X"},
	})
	if !strings.Contains(out, "# Tool Usage Instructions") {
		t.Errorf("header missing: %q", out)
	}
	if !strings.Contains(out, "DYNAMIC_X") || strings.Contains(out, "STATIC_X") {
		t.Errorf("dynamic must override static: %q", out)
	}
	if strings.Contains(out, "m.noprompt") {
		t.Errorf("tool with no prompt must be omitted: %q", out)
	}
}
