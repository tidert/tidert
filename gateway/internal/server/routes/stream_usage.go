package routes

import (
	"strings"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/fluxrt/fluxrt/gateway/internal/truncation"
)

// generatedText keeps what a stream sent the client, so a stream that ends
// before the provider reports its usage is still billed for it.
type generatedText struct {
	b strings.Builder
}

func (g *generatedText) add(chunk *schemas.BifrostStreamChunk) {
	if chunk == nil || chunk.BifrostChatResponse == nil {
		return
	}
	for _, ch := range chunk.BifrostChatResponse.Choices {
		if ch.ChatStreamResponseChoice == nil || ch.ChatStreamResponseChoice.Delta == nil {
			continue
		}
		d := ch.ChatStreamResponseChoice.Delta
		if d.Content != nil {
			g.b.WriteString(*d.Content)
		}
		if d.Reasoning != nil {
			g.b.WriteString(*d.Reasoning)
		}
		if d.Refusal != nil {
			g.b.WriteString(*d.Refusal)
		}
		for _, tc := range d.ToolCalls {
			if tc.Function.Name != nil {
				g.b.WriteString(*tc.Function.Name)
			}
			g.b.WriteString(tc.Function.Arguments)
		}
	}
}

// fillMissingUsage counts what the provider did not report: the prompt that
// was sent and the text that was generated. A provider's own numbers always
// win.
func fillMissingUsage(acc *usageAccumulator, req *schemas.BifrostChatRequest, out *generatedText) {
	if req == nil {
		return
	}
	if acc.prompt == 0 {
		acc.prompt = promptTokens(req)
	}
	if acc.completion == 0 && out != nil {
		acc.completion = truncation.TextTokens(req.Model, out.b.String())
	}
}

func promptTokens(req *schemas.BifrostChatRequest) int {
	var b strings.Builder
	for _, m := range req.Input {
		b.WriteString(string(m.Role))
		if m.Content != nil {
			if m.Content.ContentStr != nil {
				b.WriteString(*m.Content.ContentStr)
			}
			for _, blk := range m.Content.ContentBlocks {
				if blk.Text != nil {
					b.WriteString(*blk.Text)
				}
			}
		}
		if m.ChatAssistantMessage != nil {
			for _, tc := range m.ChatAssistantMessage.ToolCalls {
				if tc.Function.Name != nil {
					b.WriteString(*tc.Function.Name)
				}
				b.WriteString(tc.Function.Arguments)
			}
		}
	}
	return truncation.TextTokens(req.Model, b.String()) + 4*len(req.Input)
}
