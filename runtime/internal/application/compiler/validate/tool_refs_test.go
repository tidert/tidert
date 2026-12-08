package validate

import (
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/diagnostic"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
)

func toolRefWarnings(def *schema.AppDefinition) []string {
	bag := diagnostic.NewBag()
	CheckPromptToolReferences("", def, bag)
	var out []string
	for _, d := range bag.All() {
		if d.Code == diagnostic.CodeToolNotGranted {
			out = append(out, d.Message)
		}
	}
	return out
}

func TestPromptToolReferences(t *testing.T) {
	prompt := "If the calendar is not connected, call request_connection. Ask with ask_user."
	def := &schema.AppDefinition{Agents: []schema.Agent{{ID: "main", SystemPrompt: prompt}}}
	got := toolRefWarnings(def)
	if len(got) != 2 || !strings.Contains(strings.Join(got, " "), "request_connection") {
		t.Fatalf("both ungranted tools must be reported once: %v", got)
	}

	def.Tools = &schema.ToolsBlock{Capabilities: &schema.CapabilitiesConfig{Grant: []schema.CapabilityGrant{
		{Module: "context_builder", Tools: []string{"ask_user", "request_connection"}},
	}}}
	if got := toolRefWarnings(def); len(got) != 0 {
		t.Fatalf("granted tools are fine: %v", got)
	}

	def.Tools.Capabilities.Grant = []schema.CapabilityGrant{{Module: "context_builder"}}
	if got := toolRefWarnings(def); len(got) != 1 || !strings.Contains(got[0], "request_connection") {
		t.Fatalf("a bare context_builder grant gives ask_user, not request_connection: %v", got)
	}
}
