package routes

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestNormalizeXMLToolCalls_MimoBasic: the canonical MiMo / Qwen
// dialect — a single <tool_call> JSON block in content with no
// structured tool_calls in the message. After normalisation the calls
// should be lifted, finish_reason rewritten, and the tagged block
// stripped from content.
func TestNormalizeXMLToolCalls_MimoBasic(t *testing.T) {
	msg := map[string]any{
		"content":    `Let me check the weather.<tool_call>{"name":"get_weather","arguments":{"city":"Paris"}}</tool_call>`,
		"tool_calls": nil,
	}
	choice := map[string]any{"finish_reason": "stop"}
	if !normalizeXMLToolCalls(choice, msg) {
		t.Fatal("normaliser returned false on a valid mimo payload")
	}
	if choice["finish_reason"] != "tool_calls" {
		t.Errorf("finish_reason = %v, want tool_calls", choice["finish_reason"])
	}
	tc, ok := msg["tool_calls"].([]map[string]any)
	if !ok || len(tc) != 1 {
		t.Fatalf("tool_calls shape = %v, want 1 entry", msg["tool_calls"])
	}
	fn := tc[0]["function"].(map[string]any)
	if fn["name"] != "get_weather" {
		t.Errorf("function.name = %v, want get_weather", fn["name"])
	}
	// Arguments must be a JSON string per OpenAI spec.
	args, ok := fn["arguments"].(string)
	if !ok {
		t.Fatalf("function.arguments not a string, got %T", fn["arguments"])
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(args), &parsed); err != nil {
		t.Errorf("function.arguments is not valid JSON: %v", err)
	}
	if parsed["city"] != "Paris" {
		t.Errorf("parsed args = %v, want Paris", parsed)
	}
	if id, _ := tc[0]["id"].(string); !strings.HasPrefix(id, "call_") {
		t.Errorf("tool_call id = %q, want call_* prefix", id)
	}
	// Content must keep the prose, drop the tagged block.
	got, _ := msg["content"].(string)
	if got != "Let me check the weather." {
		t.Errorf("content after strip = %q, want %q", got, "Let me check the weather.")
	}
}

// TestNormalizeXMLToolCalls_MultipleCalls: a single response with
// multiple <tool_call> blocks should produce one entry per block.
func TestNormalizeXMLToolCalls_MultipleCalls(t *testing.T) {
	msg := map[string]any{
		"content": `<tool_call>{"name":"a","arguments":{"x":1}}</tool_call> mid <tool_call>{"name":"b","arguments":{"y":2}}</tool_call>`,
	}
	choice := map[string]any{"finish_reason": "stop"}
	if !normalizeXMLToolCalls(choice, msg) {
		t.Fatal("multi-call payload not normalised")
	}
	tc, _ := msg["tool_calls"].([]map[string]any)
	if len(tc) != 2 {
		t.Fatalf("got %d tool_calls, want 2", len(tc))
	}
	names := []string{
		tc[0]["function"].(map[string]any)["name"].(string),
		tc[1]["function"].(map[string]any)["name"].(string),
	}
	if names[0] != "a" || names[1] != "b" {
		t.Errorf("call names = %v, want [a b]", names)
	}
	if got, _ := msg["content"].(string); got != "mid" {
		t.Errorf("content = %q, want %q", got, "mid")
	}
}

// TestNormalizeXMLToolCalls_StructuredAlreadyPresent: a provider that
// already emits proper tool_calls should be passed through unchanged
// even if there's incidentally a <tool_call> string in content (e.g.
// quoted by the user in a transcript).
func TestNormalizeXMLToolCalls_StructuredAlreadyPresent(t *testing.T) {
	existing := []map[string]any{
		{"id": "call_xyz", "type": "function", "function": map[string]any{"name": "real", "arguments": "{}"}},
	}
	msg := map[string]any{
		"content":    `here is the format: <tool_call>{"name":"x"}</tool_call>`,
		"tool_calls": existing,
	}
	choice := map[string]any{"finish_reason": "stop"}
	if normalizeXMLToolCalls(choice, msg) {
		t.Fatal("normaliser fired despite pre-existing structured tool_calls")
	}
	if choice["finish_reason"] != "stop" {
		t.Errorf("finish_reason changed to %v", choice["finish_reason"])
	}
}

// TestNormalizeXMLToolCalls_NoMatch: clean text content with no tool
// tags is left untouched.
func TestNormalizeXMLToolCalls_NoMatch(t *testing.T) {
	msg := map[string]any{
		"content":    "regular assistant response with no calls",
		"tool_calls": nil,
	}
	choice := map[string]any{"finish_reason": "stop"}
	if normalizeXMLToolCalls(choice, msg) {
		t.Fatal("normaliser fired on plain content")
	}
}

// TestNormalizeXMLToolCalls_FunctionCallTag: some providers wrap their
// calls in `<function_call>` instead of `<tool_call>`. Same lift logic.
func TestNormalizeXMLToolCalls_FunctionCallTag(t *testing.T) {
	msg := map[string]any{
		"content": `<function_call>{"name":"calc","arguments":{"a":1,"b":2}}</function_call>`,
	}
	choice := map[string]any{"finish_reason": "stop"}
	if !normalizeXMLToolCalls(choice, msg) {
		t.Fatal("function_call tag not recognised")
	}
	tc, _ := msg["tool_calls"].([]map[string]any)
	if len(tc) != 1 {
		t.Fatalf("got %d, want 1", len(tc))
	}
	if tc[0]["function"].(map[string]any)["name"] != "calc" {
		t.Errorf("call name not parsed")
	}
}

// TestNormalizeXMLToolCalls_FencedJSON: some providers wrap the JSON
// body in ```json ... ``` fences inside the tag. Strip them.
func TestNormalizeXMLToolCalls_FencedJSON(t *testing.T) {
	msg := map[string]any{
		"content": "<tool_call>```json\n{\"name\":\"x\",\"arguments\":{\"a\":1}}\n```</tool_call>",
	}
	choice := map[string]any{"finish_reason": "stop"}
	if !normalizeXMLToolCalls(choice, msg) {
		t.Fatal("fenced json inside tool_call not parsed")
	}
}

// TestNormalizeXMLToolCalls_PreservesLength: a "length" finish_reason
// (output token cap) must not be silently rewritten to tool_calls.
func TestNormalizeXMLToolCalls_PreservesLength(t *testing.T) {
	msg := map[string]any{
		"content": `<tool_call>{"name":"x","arguments":{}}</tool_call>`,
	}
	choice := map[string]any{"finish_reason": "length"}
	if !normalizeXMLToolCalls(choice, msg) {
		t.Fatal("expected lift even when truncated")
	}
	if choice["finish_reason"] != "length" {
		t.Errorf("finish_reason overwritten to %v, want length", choice["finish_reason"])
	}
}
