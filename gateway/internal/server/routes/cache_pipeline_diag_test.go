package routes

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	anthropicprov "github.com/maximhq/bifrost/core/providers/anthropic"
	"github.com/maximhq/bifrost/core/schemas"
)

// Diagnostic: run the REAL request pipeline the chat handler uses for an
// Anthropic provider and check at each stage whether a client cache_control
// marker survives. Isolates gateway-side loss from Bifrost/Anthropic.
func TestDiag_CacheControlSurvivesPipeline(t *testing.T) {
	req := openAIChatRequest{
		Model: "claude-haiku-4.5",
		Messages: []openAIChatMessage{
			{Role: "system", Content: "a stable system prompt"},
			{Role: "user", Content: []any{
				map[string]any{
					"type":          "text",
					"text":          "big cacheable reference block",
					"cache_control": map[string]any{"type": "ephemeral"},
				},
				map[string]any{"type": "text", "text": "the actual question"},
			}},
		},
	}

	// Stage 1: normalization (messagenorm), exactly as the handler calls it.
	normalizeRequestForProvider(&req, "anthropic", "claude-haiku-4.5")

	// After normalization: does the user block still carry cache_control?
	foundAfterNorm := false
	for _, m := range req.Messages {
		if blocks, ok := m.Content.([]any); ok {
			for _, b := range blocks {
				if obj, ok := b.(map[string]any); ok {
					if _, has := obj["cache_control"]; has {
						foundAfterNorm = true
					}
				}
			}
		}
	}
	t.Logf("cache_control present in raw content AFTER normalize: %v", foundAfterNorm)

	// Stage 2: convertMessages + buildParams + auto-injection, as the handler does.
	messages := convertMessages(req.Messages)
	params := buildParams(req)
	enablePromptCaching(schemas.Anthropic, messages, params)

	// Does the typed bfReq carry a cache breakpoint anywhere?
	foundTyped := false
	for _, m := range messages {
		if m.Content == nil {
			continue
		}
		for _, blk := range m.Content.ContentBlocks {
			if blk.CacheControl != nil {
				foundTyped = true
				t.Logf("cache breakpoint on message role=%s", m.Role)
			}
		}
	}
	if params != nil {
		for _, tl := range params.Tools {
			if tl.CacheControl != nil {
				foundTyped = true
				t.Logf("cache breakpoint on tool")
			}
		}
	}
	t.Logf("cache_control present in TYPED bfReq: %v", foundTyped)

	if !foundTyped {
		t.Fatal("cache_control lost before Bifrost — gateway pipeline strips it")
	}

	// Stage 3: run Bifrost's actual Anthropic marshaling and inspect the
	// wire JSON — this is exactly what gets sent to api.anthropic.com.
	bfReq := &schemas.BifrostChatRequest{
		Provider: schemas.Anthropic,
		Model:    "claude-haiku-4.5",
		Input:    messages,
		Params:   params,
	}
	bctx := schemas.NewBifrostContext(context.Background(), time.Now().Add(time.Minute))
	anthReq, err := anthropicprov.ToAnthropicChatRequest(bctx, bfReq)
	if err != nil {
		t.Fatalf("ToAnthropicChatRequest: %v", err)
	}
	wire, err := json.Marshal(anthReq)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	t.Logf("anthropic wire body: %s", string(wire))
	if !strings.Contains(string(wire), "cache_control") {
		t.Fatal("cache_control ABSENT from the Anthropic wire body — Bifrost drops it")
	}
	t.Log("cache_control PRESENT in the Anthropic wire body")
}
