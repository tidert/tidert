package routes

import "testing"

func cacheMarked(v any) bool {
	switch c := v.(type) {
	case map[string]any:
		return c["cache_control"] != nil
	case []any:
		for _, p := range c {
			if cacheMarked(p) {
				return true
			}
		}
	}
	return false
}

func TestClaudeBehindAnAggregatorIsCachedWithoutCallerMarkers(t *testing.T) {
	req := openAIChatRequest{
		Model: "anthropic/claude-sonnet-5.5",
		Messages: []openAIChatMessage{
			{Role: "system", Content: "stable system prompt"},
			{Role: "user", Content: "how many deals?"},
			{Role: "assistant", ToolCalls: []map[string]any{{"id": "c1", "type": "function"}}},
			{Role: "tool", ToolCallID: "c1", Content: "a 40 kB tool result"},
		},
		Tools: []map[string]any{{"type": "function", "function": map[string]any{"name": "a"}}, {"type": "function", "function": map[string]any{"name": "b"}}},
	}
	if hasWireCacheMarkers(req) || !takesAnthropicMarkers(req.Model) {
		t.Fatal("precondition: no caller marker, a Claude model")
	}
	markWireCachePrefix(&req)
	params := keepWireCacheMarkers(nil, req)
	msgs := params.ExtraParams["messages"].([]openAIChatMessage)
	if !cacheMarked(msgs[0].Content) {
		t.Fatal("the system prompt must carry a cache breakpoint")
	}
	if !cacheMarked(msgs[3].Content) {
		t.Fatal("the last message must carry a cache breakpoint, so the history is read from cache on the next call")
	}
	if cacheMarked(msgs[1].Content) {
		t.Fatal("only the system prompt, the last message and the last tool are marked")
	}
	tools := params.ExtraParams["tools"].([]map[string]any)
	if tools[0]["cache_control"] != nil || tools[1]["cache_control"] == nil {
		t.Fatal("the last tool carries the breakpoint")
	}
	if takesAnthropicMarkers("openai/gpt-5") {
		t.Fatal("models that cache by themselves get no marker")
	}
}
