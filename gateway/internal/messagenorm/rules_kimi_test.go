package messagenorm

import "testing"

func kimiCall(id, name string) map[string]any {
	return map[string]any{"id": id, "type": "function", "function": map[string]any{"name": name, "arguments": "{}"}}
}

func TestKimiToolCallIDsFollowTheModelFormat(t *testing.T) {
	req := &Request{Messages: []Message{
		{Role: "user", Content: "fix it"},
		{Role: "assistant", Content: "", ToolCalls: []map[string]any{kimiCall("run_command_0_ab", "run_command"), kimiCall("call_9", "read_file")}},
		{Role: "tool", ToolCallID: "run_command_0_ab", Content: "ok"},
		{Role: "tool", ToolCallID: "call_9", Content: "data"},
		{Role: "assistant", Content: "", ToolCalls: []map[string]any{kimiCall("run_command_0_ab", "run_command")}},
		{Role: "tool", ToolCallID: "run_command_0_ab", Content: "again"},
	}}
	Normalize(req, "cloudflare", "@cf/moonshotai/kimi-k2.7-code")
	want := []string{"functions.run_command:0", "functions.read_file:1", "functions.run_command:2"}
	got := []string{req.Messages[1].ToolCalls[0]["id"].(string), req.Messages[1].ToolCalls[1]["id"].(string), req.Messages[4].ToolCalls[0]["id"].(string)}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("call %d: id %q, want %q", i, got[i], want[i])
		}
	}
	results := []string{req.Messages[2].ToolCallID, req.Messages[3].ToolCallID, req.Messages[5].ToolCallID}
	for i := range want {
		if results[i] != want[i] {
			t.Fatalf("result %d answers %q, want %q", i, results[i], want[i])
		}
	}
	if ruleKimiToolCallIDs.Applies(req) {
		t.Fatal("ids already in the model's format are left alone")
	}
}

func TestKimiToolCallIDsLeaveOtherModelsAlone(t *testing.T) {
	req := &Request{Messages: []Message{
		{Role: "user", Content: "fix it"},
		{Role: "assistant", Content: "", ToolCalls: []map[string]any{kimiCall("call_9", "read_file")}},
		{Role: "tool", ToolCallID: "call_9", Content: "data"},
	}}
	Normalize(req, "cloudflare", "glm-5.3-flash")
	if id := req.Messages[1].ToolCalls[0]["id"].(string); id != "call_9" {
		t.Fatalf("another model's ids changed to %q", id)
	}
	if req.Messages[2].ToolCallID != "call_9" {
		t.Fatalf("another model's result id changed to %q", req.Messages[2].ToolCallID)
	}
}
