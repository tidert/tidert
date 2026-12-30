package runtime

import (
	"testing"

	"github.com/tidert/tidert/runtime/pkg/harness/llm"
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
	offered := []llm.ToolSpec{{Name: "mcp_shop__current_page"}, {Name: "context_builder__execute_tool"}, {Name: "alpha__list"}, {Name: "beta__list"}}
	calls := []llm.ChatToolCall{{Name: "context_builder.current_page"}, {Name: "context_builder_current_page"}, {Name: "context_builder.list"}, {Name: "context_builder.execute_tool"}}
	canonicalizeToolCallNames(calls, offered)
	for i, want := range []string{"mcp_shop.current_page", "mcp_shop.current_page", "context_builder.list", "context_builder.execute_tool"} {
		if calls[i].Name != want {
			t.Errorf("call %d → %q, want %q", i, calls[i].Name, want)
		}
	}
}

// Production, 2026-12-27: an agent wrote « mcp_shop_search_tools » for its search of tools, and the call was refused.
func TestUnprefix_ABuiltinToolUnderAServersPrefixIsReached(t *testing.T) {
	offered := []llm.ToolSpec{{Name: "context_builder__search_tools"}, {Name: "context_builder__execute_tool"},
		{Name: "context_builder__use_skill"}, {Name: "mcp_shop__list_orders"}}
	reachable := []llm.ToolSpec{{Name: "mcp_index__search_tools"}, {Name: "mcp_stock__count"}}
	cases := map[string]string{
		"mcp_shop_search_tools":         "context_builder.search_tools",
		"mcp_shop__search_tools":        "context_builder.search_tools",
		"mcp_shop.execute_tool":         "context_builder.execute_tool",
		"mcp_stock_search_tools":        "context_builder.search_tools",
		"mcp_shop_use_skill":            "context_builder.use_skill",
		"mcp_unknown_use_skill":         "mcp_unknown_use_skill",
		"mcp_index_search_tools":        "mcp_index_search_tools",
		"mcp_index__search_tools":       "mcp_index__search_tools",
		"mcp_unknown_search_tools":      "mcp_unknown_search_tools",
		"mcp_shop_get_tool":             "mcp_shop_get_tool",
		"mcp_shop__list_orders":         "mcp_shop__list_orders",
		"context_builder__search_tools": "context_builder__search_tools",
		"mcp_shopsearch_tools":          "mcp_shopsearch_tools",
		"search_tools":                  "search_tools",
	}
	for in, want := range cases {
		calls := []llm.ChatToolCall{{Name: in}}
		unprefixBuiltinTools(calls, offered, reachable)
		if calls[0].Name != want {
			t.Errorf("%q → %q, want %q", in, calls[0].Name, want)
		}
	}
}

func TestCanonicalize_AnAnswerWithoutToolCallsCostsNothing(t *testing.T) {
	reachable := []llm.ToolSpec{{Name: "shop__archive_order"}, {Name: "shop__find_order"}}
	if n := testing.AllocsPerRun(100, func() { canonicalizeToolCallNames(nil, reachable[:1], reachable) }); n != 0 {
		t.Fatalf("no tool call to name: %v allocations, want none", n)
	}
}
