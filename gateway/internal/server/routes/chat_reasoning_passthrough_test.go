package routes

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/maximhq/bifrost/core/schemas"
)

func TestCaptureExtraParams_SplitsKnownFromExtra(t *testing.T) {
	body := []byte(`{
		"model":"deepseek-v4-pro",
		"messages":[{"role":"user","content":"hi"}],
		"max_tokens":100,
		"temperature":0.4,
		"reasoning_effort":"high",
		"thinking":{"type":"enabled"},
		"top_k":40
	}`)
	var req openAIChatRequest
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatal(err)
	}
	captureExtraParams(&req, body)

	for _, k := range []string{"model", "messages", "max_tokens", "temperature"} {
		if _, ok := req.Extra[k]; ok {
			t.Fatalf("known field %q leaked into Extra", k)
		}
	}
	if got, _ := req.Extra["reasoning_effort"].(string); got != "high" {
		t.Fatalf("reasoning_effort not captured: %#v", req.Extra["reasoning_effort"])
	}
	if _, ok := req.Extra["thinking"]; !ok {
		t.Fatal("thinking not captured")
	}
	if _, ok := req.Extra["top_k"]; !ok {
		t.Fatal("top_k not captured")
	}
}

// The root-cause regression: the DeepSeek V4 thinking rule injects
// reasoning_effort=high, and that injection must survive back onto the
// request so the dispatcher forwards it. Before the fix it was dropped.
func TestNormalizeRequestForProvider_DeepSeekV4Pro_PlumbsReasoningEffort(t *testing.T) {
	req := &openAIChatRequest{
		Model:    "deepseek-v4-pro",
		Messages: []openAIChatMessage{{Role: "user", Content: "hi"}},
	}
	normalizeRequestForProvider(req, "deepseek", "deepseek-v4-pro")
	if got, _ := req.Extra["reasoning_effort"].(string); got != "high" {
		t.Fatalf("expected reasoning_effort=high plumbed back, got %#v", req.Extra)
	}
}

func TestNormalizeRequestForProvider_HonoursClientReasoningEffort(t *testing.T) {
	req := &openAIChatRequest{
		Model:    "deepseek-v4-pro",
		Messages: []openAIChatMessage{{Role: "user", Content: "hi"}},
		Extra:    map[string]any{"reasoning_effort": "low"},
	}
	normalizeRequestForProvider(req, "deepseek", "deepseek-v4-pro")
	if got, _ := req.Extra["reasoning_effort"].(string); got != "low" {
		t.Fatalf("client reasoning_effort overwritten: got %v", req.Extra["reasoning_effort"])
	}
}

func TestNormalizeRequestForProvider_PlumbsClaudeThinkingHeader(t *testing.T) {
	req := &openAIChatRequest{
		Model:    "claude-sonnet-4-thinking",
		Messages: []openAIChatMessage{{Role: "user", Content: "hi"}},
	}
	normalizeRequestForProvider(req, "anthropic", "claude-sonnet-4-thinking")
	if v := req.Headers["anthropic-beta"]; !strings.Contains(v, "interleaved-thinking") {
		t.Fatalf("expected anthropic-beta interleaved-thinking header plumbed back, got %q", v)
	}
}

func TestAttachExtraParams_FoldsAndAllocates(t *testing.T) {
	p := attachExtraParams(nil, map[string]any{"reasoning_effort": "high"})
	if p == nil || p.ExtraParams["reasoning_effort"] != "high" {
		t.Fatalf("attach to nil params failed: %#v", p)
	}

	tp := 0.9
	p2 := attachExtraParams(&schemas.ChatParameters{TopP: &tp}, map[string]any{
		"thinking": map[string]any{"type": "enabled"},
	})
	if p2.TopP == nil || *p2.TopP != 0.9 {
		t.Fatal("existing typed param clobbered")
	}
	if _, ok := p2.ExtraParams["thinking"]; !ok {
		t.Fatal("extra not folded into existing params")
	}

	if attachExtraParams(nil, nil) != nil {
		t.Fatal("nil params with no extras should stay nil")
	}
}

func TestMergeNormalizationHeaders_AppendsWithoutClobber(t *testing.T) {
	bfCtx, cancel := schemas.NewBifrostContextWithCancel(context.Background())
	defer cancel()
	bfCtx.SetValue(schemas.BifrostContextKeyExtraHeaders, map[string][]string{
		"anthropic-beta": {"oauth-2025-04-20"},
	})
	mergeNormalizationHeaders(bfCtx, map[string]string{
		"anthropic-beta": "interleaved-thinking-2025-05-14",
	})
	got, ok := bfCtx.Value(schemas.BifrostContextKeyExtraHeaders).(map[string][]string)
	if !ok {
		t.Fatal("extra headers missing after merge")
	}
	joined := strings.Join(got["anthropic-beta"], ",")
	if !strings.Contains(joined, "oauth-2025-04-20") || !strings.Contains(joined, "interleaved-thinking") {
		t.Fatalf("merge lost a header value: %q", joined)
	}
}
