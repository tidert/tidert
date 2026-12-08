package integration_test

import (
	"context"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime/context/index"
	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime/context/injection"
	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime/context/prompt"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	domainmodule "github.com/fluxrt/fluxrt/runtime/internal/domain/module"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
	"github.com/fluxrt/fluxrt/runtime/internal/transport/server"
	"github.com/fluxrt/fluxrt/runtime/pkg/module"
)

func buildRegistryWith(t *testing.T, m domainmodule.Module) *module.Registry {
	t.Helper()
	reg := module.NewRegistry()
	if err := reg.Register(func() domainmodule.Module { return m }); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := reg.Start(context.Background(), m.Manifest().ID); err != nil {
		t.Fatalf("start %s: %v", m.Manifest().ID, err)
	}
	return reg
}

type promptModule struct {
	*fakeModule
	sections []domainmodule.PromptSection
	dynamic  map[string]string
}

func (p *promptModule) PromptSections(domainmodule.PromptScope) []domainmodule.PromptSection {
	return p.sections
}
func (p *promptModule) DynamicToolPrompts(domainmodule.PromptScope) map[string]string {
	return p.dynamic
}

func TestPromptInjection_E2E_ContributorToPrompt(t *testing.T) {
	fm := newFakeModule("vault", tool.Spec{
		Name:        "open",
		Description: "Open the vault and read a secret.",
		RiskLevel:   tool.RiskLow,
		ToolPrompt:  "VAULT_STATIC_TOOL_PROMPT_zzz",
	})
	pm := &promptModule{
		fakeModule: fm,
		sections: []domainmodule.PromptSection{
			{Title: "Vault", Priority: 50, Content: "VAULT_MODULE_SECTION_zzz"},
		},
		dynamic: map[string]string{"vault.open": "VAULT_DYNAMIC_TOOL_PROMPT_zzz"},
	}
	reg := buildRegistryWith(t, pm)

	actions := server.RegistryActions(reg)
	contributors := server.RegistryContributors(reg)
	universe := actions.ForApp("", "")

	caps := &schema.CapabilitiesConfig{DefaultPolicy: schema.CapAuto, MaxRiskLevel: schema.RiskLevel(tool.RiskHigh)}
	assemble := func(agent *schema.Agent) string {
		idx := index.NewBuilder().Build(true, caps, agent, universe)
		authorized := make([]string, 0, len(idx.Categories))
		for m := range idx.Categories {
			authorized = append(authorized, m)
		}
		secs, dyn := contributors.Gather(domainmodule.PromptScope{AgentID: agent.ID, Role: agent.Role}, authorized)
		return prompt.NewAssembler().Assemble(prompt.PromptContext{
			Agent:              agent,
			InjectionMode:      injection.ModeDiscovery,
			ToolIndex:          idx,
			InjectedTools:      []llm.ToolSpec{{Name: "search_tools", Description: "Discover."}, {Name: "execute_tool", Description: "Execute."}},
			ModuleSections:     secs,
			DynamicToolPrompts: dyn,
		})
	}

	authorized := assemble(&schema.Agent{ID: "a", Role: "assistant", Modules: schema.AgentModules{{ID: "vault"}}})
	restricted := assemble(&schema.Agent{ID: "b", Role: "assistant", Modules: schema.AgentModules{{ID: "other"}}})

	for _, want := range []string{"vault", "VAULT_MODULE_SECTION_zzz", "VAULT_DYNAMIC_TOOL_PROMPT_zzz"} {
		if !strings.Contains(authorized, want) {
			t.Errorf("authorized agent missing %q\n--- prompt ---\n%s", want, authorized)
		}
	}
	if strings.Contains(authorized, "VAULT_STATIC_TOOL_PROMPT_zzz") {
		t.Errorf("dynamic tool prompt should override static — static leaked\n%s", authorized)
	}
	for _, leak := range []string{"vault", "VAULT_MODULE_SECTION_zzz", "VAULT_DYNAMIC_TOOL_PROMPT_zzz", "VAULT_STATIC_TOOL_PROMPT_zzz", "open"} {
		if strings.Contains(restricted, leak) {
			t.Errorf("LEAK: unauthorized agent saw %q\n--- prompt ---\n%s", leak, restricted)
		}
	}
}
