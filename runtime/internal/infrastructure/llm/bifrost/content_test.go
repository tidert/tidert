package bifrost

import (
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

func TestBuildChatRequest_ContentAlwaysPresent(t *testing.T) {
	s := &Service{}
	req := &llm.ChatRequest{
		Provider: "deepseek",
		Model:    "deepseek-v4-flash",
		Messages: []llm.ChatMessage{
			{Role: "user", Content: "hi"},
			{Role: "assistant", ToolCalls: []llm.ChatToolCall{{ID: "c1", Name: "filesystem.read"}}},
			{Role: "tool", ToolCallID: "c1", Content: "result"},
		},
	}
	out := s.buildChatRequest(req)
	if len(out.Input) != len(req.Messages) {
		t.Fatalf("got %d messages, want %d", len(out.Input), len(req.Messages))
	}
	for i := range out.Input {
		m := out.Input[i]
		if m.Content == nil || m.Content.ContentStr == nil {
			t.Fatalf("message[%d] role=%q has a nil content field — DeepSeek rejects missing `content`", i, m.Role)
		}
	}
	if got := *out.Input[1].Content.ContentStr; got != "" {
		t.Fatalf("assistant tool_call message content = %q, want empty string", got)
	}
}
