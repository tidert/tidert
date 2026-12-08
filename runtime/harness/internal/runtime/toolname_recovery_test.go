package runtime

import (
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

func TestCanonicalize_BareActionRecovery(t *testing.T) {
	offered := []llm.ToolSpec{
		{Name: "filesystem__read"},
		{Name: "filesystem__glob"},
		{Name: "bash__run"},

		{Name: "alpha__list"},
		{Name: "beta__list"},
	}
	cases := []struct{ in, want string }{
		{"read", "filesystem.read"},
		{"filesystem__read", "filesystem.read"},
		{"filesystem_read", "filesystem.read"},
		{"filesystem.read", "filesystem.read"},
		{"run", "bash.run"},
		{"bash_run", "bash.run"},
		{"agent", "agent_spawn.agent"},
		{"search_tools", "context_builder.search_tools"},
		{"list", "list"},
		{"nonexistent", "nonexistent"},
	}
	calls := make([]llm.ChatToolCall, len(cases))
	for i, c := range cases {
		calls[i] = llm.ChatToolCall{Name: c.in}
	}
	canonicalizeToolCallNames(calls, offered)
	for i, c := range cases {
		if got := calls[i].Name; got != c.want {
			t.Errorf("%q → %q, want %q", c.in, got, c.want)
		}
	}
}

func TestCanonicalize_MCPWireAlias(t *testing.T) {
	offered := []llm.ToolSpec{
		{Name: "filesystem__read"},
		{Name: "echo", Canonical: "mcp_everything.echo"},
		{Name: "sequentialthinking", Canonical: "mcp_sequential_thinking.sequentialthinking"},
	}
	cases := []struct{ in, want string }{
		{"echo", "mcp_everything.echo"},
		{"sequentialthinking", "mcp_sequential_thinking.sequentialthinking"},
		{"filesystem__read", "filesystem.read"},
		{"read", "filesystem.read"},
	}
	calls := make([]llm.ChatToolCall, len(cases))
	for i, c := range cases {
		calls[i] = llm.ChatToolCall{Name: c.in}
	}
	canonicalizeToolCallNames(calls, offered)
	for i, c := range cases {
		if got := calls[i].Name; got != c.want {
			t.Errorf("%q → %q, want %q", c.in, got, c.want)
		}
	}
}

func TestCanonicalize_ConnectorToolsInsideRunParallelAndExecuteTool(t *testing.T) {
	offered := []llm.ToolSpec{
		{Name: "context_builder__run_parallel"},
		{Name: "context_builder__execute_tool"},
		{Name: "web__search"},
		{Name: "connector_web_contacts_find_contacts", Canonical: "connector.web_contacts.find_contacts"},
		{Name: "connector_annuaire_entreprises_search_companies", Canonical: "connector.annuaire_entreprises.search_companies"},
	}
	calls := []llm.ChatToolCall{
		{Name: "context_builder__run_parallel", Arguments: map[string]any{"tasks": []any{
			map[string]any{"tool": "connector_web_contacts_find_contacts", "args": map[string]any{"website": "avanci.fr"}},
			map[string]any{"tool": "web__search", "args": map[string]any{"query": "x"}},
			map[string]any{"name": "connector_annuaire_entreprises_search_companies"},
		}}},
		{Name: "execute_tool", Arguments: map[string]any{"name": "connector_web_contacts_find_contacts"}},
	}
	canonicalizeToolCallNames(calls, offered)
	items := calls[0].Arguments["tasks"].([]any)
	got := []string{items[0].(map[string]any)["tool"].(string), items[1].(map[string]any)["tool"].(string), items[2].(map[string]any)["name"].(string), calls[1].Arguments["name"].(string)}
	want := []string{"connector.web_contacts.find_contacts", "web.search", "connector.annuaire_entreprises.search_companies", "connector.web_contacts.find_contacts"}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("sub-call %d: %q, want %q", i, got[i], want[i])
		}
	}
	if calls[0].Name != "context_builder.run_parallel" || calls[1].Name != "context_builder.execute_tool" {
		t.Fatalf("outer names: %q %q", calls[0].Name, calls[1].Name)
	}
}

// Production, 2026-12-07: an agent in focused mode called « context_builder.current_page » five times, mixing the
// prefix of execute_tool with an offered tool's action; each call failed « module context_builder not registered ».
func TestCanonicalize_AnActionUnderTheContextBuilderPrefixReachesItsTool(t *testing.T) {
	offered := []llm.ToolSpec{{Name: "mcp_venues__current_page"}, {Name: "context_builder__execute_tool"}, {Name: "alpha__list"}, {Name: "beta__list"}}
	calls := []llm.ChatToolCall{{Name: "context_builder.current_page"}, {Name: "context_builder_current_page"}, {Name: "context_builder.list"}, {Name: "context_builder.execute_tool"}}
	canonicalizeToolCallNames(calls, offered)
	for i, want := range []string{"mcp_venues.current_page", "mcp_venues.current_page", "context_builder.list", "context_builder.execute_tool"} {
		if calls[i].Name != want {
			t.Errorf("call %d → %q, want %q", i, calls[i].Name, want)
		}
	}
}
