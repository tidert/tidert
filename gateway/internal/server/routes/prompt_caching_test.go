package routes

import (
	"testing"

	"github.com/maximhq/bifrost/core/schemas"
)

func sysMsg(text string) schemas.ChatMessage {
	return schemas.ChatMessage{
		Role:    schemas.ChatMessageRoleSystem,
		Content: &schemas.ChatMessageContent{ContentStr: &text},
	}
}

func toolWith(name string) schemas.ChatTool {
	return schemas.ChatTool{
		Type:     schemas.ChatToolTypeFunction,
		Function: &schemas.ChatToolFunction{Name: name},
	}
}

func TestParseCacheControl(t *testing.T) {
	cc := parseCacheControl(map[string]any{"type": "ephemeral", "ttl": "1h"})
	if cc == nil || cc.Type != schemas.CacheControlTypeEphemeral || cc.TTL == nil || *cc.TTL != "1h" {
		t.Fatalf("bad parse: %+v", cc)
	}
	if parseCacheControl(nil) != nil || parseCacheControl("nope") != nil {
		t.Fatal("non-object must be nil")
	}
	// Missing type defaults to ephemeral.
	if cc := parseCacheControl(map[string]any{}); cc == nil || cc.Type != schemas.CacheControlTypeEphemeral {
		t.Fatalf("default type: %+v", cc)
	}
}

func TestEnablePromptCaching_AnthropicMarksSystemAndLastTool(t *testing.T) {
	msgs := []schemas.ChatMessage{sysMsg("big stable system prompt")}
	params := &schemas.ChatParameters{Tools: []schemas.ChatTool{toolWith("a"), toolWith("b")}}

	enablePromptCaching(schemas.Anthropic, msgs, params)

	// System string was converted to a cached block.
	sysBlocks := msgs[0].Content.ContentBlocks
	if len(sysBlocks) != 1 || sysBlocks[0].CacheControl == nil {
		t.Fatalf("system must carry a cache breakpoint: %+v", sysBlocks)
	}
	// Only the LAST tool is marked.
	if params.Tools[0].CacheControl != nil {
		t.Fatal("first tool must NOT be marked")
	}
	if params.Tools[1].CacheControl == nil {
		t.Fatal("last tool must be marked")
	}
}

func TestEnablePromptCaching_NoOpForOpenAI(t *testing.T) {
	msgs := []schemas.ChatMessage{sysMsg("system")}
	params := &schemas.ChatParameters{Tools: []schemas.ChatTool{toolWith("a")}}

	enablePromptCaching(schemas.OpenAI, msgs, params)

	if msgs[0].Content.ContentBlocks != nil {
		t.Fatal("OpenAI must be left untouched (auto-caching)")
	}
	if params.Tools[0].CacheControl != nil {
		t.Fatal("OpenAI tools must not be marked")
	}
}

func TestEnablePromptCaching_RespectsClientBreakpoints(t *testing.T) {
	// Client already placed a breakpoint on a tool → we must not add ours.
	marked := toolWith("a")
	marked.CacheControl = &schemas.CacheControl{Type: schemas.CacheControlTypeEphemeral}
	msgs := []schemas.ChatMessage{sysMsg("system")}
	params := &schemas.ChatParameters{Tools: []schemas.ChatTool{marked, toolWith("b")}}

	enablePromptCaching(schemas.Anthropic, msgs, params)

	// System stays a plain string (we didn't touch anything).
	if msgs[0].Content.ContentBlocks != nil {
		t.Fatal("must not inject when the client already manages caching")
	}
	if params.Tools[1].CacheControl != nil {
		t.Fatal("must not add a breakpoint when the client already placed one")
	}
}
