package runtime

import (
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

func text(s string) []sessionstore.MessagePart {
	return []sessionstore.MessagePart{{Type: sessionstore.PartTypeText, Text: s}}
}

func TestPromoteFound_ATooFoundBySearchIsOfferedDirectlyNextRound(t *testing.T) {
	offered := []llm.ToolSpec{{Name: "context_builder__search_tools"}, {Name: "context_builder__execute_tool"}}
	reachable := []llm.ToolSpec{{Name: "mcp_venues__save_automation"}, {Name: "mcp_venues__check_automation"}, {Name: "mcp_venues__find_costs"}}
	calls := []llm.ChatToolCall{
		{Name: "context_builder.search_tools", Arguments: map[string]any{"query": "save an automation"}},
		{Name: "context_builder.execute_tool", Arguments: map[string]any{"name": "mcp_venues.find_costs", "params": map[string]any{}}},
	}
	outcomes := []ToolOutcome{
		{Status: "completed", Parts: text(`{"hits":[{"name":"mcp_venues.save_automation"},{"name":"mcp_venues.check_automation"}],"returned":2}`)},
		{Status: "completed", Parts: text(`{"ok":true}`)},
	}
	got, n := promoteFound(offered, reachable, calls, outcomes, 0)
	if n != 3 || len(got) != 5 {
		t.Fatalf("promoted %d, offered %d tools: want the two hits and the executed tool added", n, len(got))
	}
	again, n2 := promoteFound(got, reachable, calls, outcomes, n)
	if n2 != 3 || len(again) != 5 {
		t.Fatalf("a tool already offered is added again: %d", len(again))
	}
}

func TestPromoteFound_ATurnAddsAtMostItsCap(t *testing.T) {
	var reachable []llm.ToolSpec
	hits := `{"hits":[`
	for i := 0; i < 12; i++ {
		name := "mcp_x__t" + string(rune('a'+i))
		reachable = append(reachable, llm.ToolSpec{Name: name})
		if i > 0 {
			hits += ","
		}
		hits += `{"name":"mcp_x.t` + string(rune('a'+i)) + `"}`
	}
	hits += `]}`
	got, n := promoteFound(nil, reachable, []llm.ChatToolCall{{Name: "context_builder.search_tools"}}, []ToolOutcome{{Parts: text(hits)}}, 0)
	if n != maxPromotedPerTurn || len(got) != maxPromotedPerTurn {
		t.Fatalf("promoted %d", n)
	}
}
