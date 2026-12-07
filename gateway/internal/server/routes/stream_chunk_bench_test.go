package routes

import (
	"io"
	"testing"

	"github.com/maximhq/bifrost/core/schemas"
)

func contentChunk(id, text string) *schemas.BifrostStreamChunk {
	return &schemas.BifrostStreamChunk{BifrostChatResponse: &schemas.BifrostChatResponse{
		ID: id, Model: "gpt-4o", Created: 1730000000,
		Choices: []schemas.BifrostResponseChoice{{Index: 0, ChatStreamResponseChoice: &schemas.ChatStreamResponseChoice{
			Delta: &schemas.ChatStreamResponseChoiceDelta{Content: &text},
		}}},
	}}
}

func BenchmarkStreamChunkEncode(b *testing.B) {
	c := contentChunk("chatcmpl-abc", " the")
	b.ReportAllocs()
	for b.Loop() {
		_ = writeSSEEvent(io.Discard, bifrostStreamChunkToLiteLLM(c, "chatcmpl-abc"))
	}
}
