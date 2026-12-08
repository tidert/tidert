package prompt_test

import (
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime/context/index"
	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime/context/injection"
	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime/context/prompt"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/policy"
	domainmodule "github.com/fluxrt/fluxrt/runtime/internal/domain/module"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

func TestPromptAuthz_NeverLeaksUnauthorizedModule(t *testing.T) {
	universe := []policy.AvailableAction{
		{
			Module: "secretmod", Action: "danger",
			Spec: &tool.Spec{
				Name: "secretmod.danger", Description: "Do a secret dangerous thing.",
				RiskLevel: tool.RiskLow, ToolPrompt: "SECRET_TOOL_PROMPT_xyz",
			},
		},
		{
			Module: "common", Action: "ping",
			Spec: &tool.Spec{
				Name: "common.ping", Description: "Ping something common.", RiskLevel: tool.RiskLow,
			},
		},
	}
	caps := &schema.CapabilitiesConfig{DefaultPolicy: schema.CapAuto, MaxRiskLevel: schema.RiskLevel(tool.RiskHigh)}

	authorizedSections := func(idx *index.ToolIndex) []domainmodule.PromptSection {
		secs := make([]domainmodule.PromptSection, 0, len(idx.Categories))
		for m := range idx.Categories {
			secs = append(secs, domainmodule.PromptSection{
				Title:   m,
				Content: "MODULE_SECTION_" + m + "_xyz",
			})
		}
		return secs
	}

	build := func(agent *schema.Agent) string {
		idx := index.NewBuilder().Build(true, caps, agent, universe)
		return prompt.NewAssembler().Assemble(prompt.PromptContext{
			Agent:          agent,
			InjectionMode:  injection.ModeDiscovery,
			ToolIndex:      idx,
			InjectedTools:  []llm.ToolSpec{{Name: "search_tools", Description: "Discover tools."}, {Name: "execute_tool", Description: "Execute a tool."}},
			ModuleSections: authorizedSections(idx),
		})
	}

	agentA := &schema.Agent{ID: "privileged", Role: "assistant",
		Modules: schema.AgentModules{{ID: "secretmod"}, {ID: "common"}}}
	agentB := &schema.Agent{ID: "restricted", Role: "assistant",
		Modules: schema.AgentModules{{ID: "common"}}}

	promptA := build(agentA)
	promptB := build(agentB)

	for _, want := range []string{"secretmod", "SECRET_TOOL_PROMPT_xyz", "MODULE_SECTION_secretmod_xyz"} {
		if !strings.Contains(promptA, want) {
			t.Errorf("authorized agent A should see %q\n--- prompt A ---\n%s", want, promptA)
		}
	}
	for _, leak := range []string{"secretmod", "SECRET_TOOL_PROMPT_xyz", "MODULE_SECTION_secretmod_xyz", "danger"} {
		if strings.Contains(promptB, leak) {
			t.Errorf("LEAK: restricted agent B must NOT see %q\n--- prompt B ---\n%s", leak, promptB)
		}
	}
	if !strings.Contains(promptB, "common") || !strings.Contains(promptB, "MODULE_SECTION_common_xyz") {
		t.Errorf("agent B should still see its authorized 'common' module section\n%s", promptB)
	}
}
