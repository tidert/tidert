package routes

import (
	"testing"

	"github.com/maximhq/bifrost/core/schemas"
)

// TestBifrostToLiteLLM_ReasoningMapsToReasoningContent locks the fix: the
// upstream reasoning must surface in the standard `reasoning_content` field
// (what DeepSeek emits and our daemon reads to render the thinking block),
// not ONLY in the legacy provider_specific_fields.thinking_blocks. Without
// this the model thinks but the client sees nothing.
func TestBifrostToLiteLLM_ReasoningMapsToReasoningContent(t *testing.T) {
	reasoning := "We reason step by step about the ball price."
	bf := &schemas.BifrostChatResponse{
		Model: "deepseek-v4-pro",
		Choices: []schemas.BifrostResponseChoice{
			{
				ChatNonStreamResponseChoice: &schemas.ChatNonStreamResponseChoice{
					Message: &schemas.ChatMessage{
						ChatAssistantMessage: &schemas.ChatAssistantMessage{Reasoning: &reasoning},
					},
				},
			},
		},
	}
	out := bifrostToLiteLLM(bf)
	choices := out["choices"].([]map[string]any)
	msg := choices[0]["message"].(map[string]any)
	if msg["reasoning_content"] != reasoning {
		t.Fatalf("message.reasoning_content = %v, want %q", msg["reasoning_content"], reasoning)
	}
	psf := msg["provider_specific_fields"].(map[string]any)
	if psf["thinking_blocks"] != reasoning {
		t.Fatalf("thinking_blocks = %v, want %q (legacy field must stay populated)", psf["thinking_blocks"], reasoning)
	}
}

// TestBifrostStreamChunkToLiteLLM_MapsReasoningDelta locks the streaming half:
// the per-chunk reasoning delta was dropped entirely, so the daemon's
// assistant_reasoning_delta never fired. It must now ride in delta.reasoning_content.
func TestBifrostStreamChunkToLiteLLM_MapsReasoningDelta(t *testing.T) {
	reasoning := "thinking about it..."
	chunk := &schemas.BifrostStreamChunk{
		BifrostChatResponse: &schemas.BifrostChatResponse{
			Model: "deepseek-v4-pro",
			Choices: []schemas.BifrostResponseChoice{
				{
					ChatStreamResponseChoice: &schemas.ChatStreamResponseChoice{
						Delta: &schemas.ChatStreamResponseChoiceDelta{Reasoning: &reasoning},
					},
				},
			},
		},
	}
	out := bifrostStreamChunkToLiteLLM(chunk, "")
	choices := out["choices"].([]map[string]any)
	delta := choices[0]["delta"].(map[string]any)
	if delta["reasoning_content"] != reasoning {
		t.Fatalf("delta.reasoning_content = %v, want %q", delta["reasoning_content"], reasoning)
	}
}

// TestBifrostStreamChunkToLiteLLM_NoReasoningStaysNil guards the common path:
// a content-only chunk must leave reasoning_content nil (no spurious field).
func TestBifrostStreamChunkToLiteLLM_NoReasoningStaysNil(t *testing.T) {
	content := "hello"
	chunk := &schemas.BifrostStreamChunk{
		BifrostChatResponse: &schemas.BifrostChatResponse{
			Choices: []schemas.BifrostResponseChoice{
				{
					ChatStreamResponseChoice: &schemas.ChatStreamResponseChoice{
						Delta: &schemas.ChatStreamResponseChoiceDelta{Content: &content},
					},
				},
			},
		},
	}
	out := bifrostStreamChunkToLiteLLM(chunk, "")
	delta := out["choices"].([]map[string]any)[0]["delta"].(map[string]any)
	if delta["reasoning_content"] != nil {
		t.Fatalf("content-only chunk must keep reasoning_content nil, got %v", delta["reasoning_content"])
	}
	if delta["content"] != content {
		t.Fatalf("content = %v, want %q", delta["content"], content)
	}
}
