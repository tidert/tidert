//go:build live

package runtime_test

import (
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
)

func TestLiveMiddleware_ContentFilterBlocks(t *testing.T) {
	f := liveSetup(t)
	f.app.Definition.Runtime.Middleware = []schema.MiddlewareEntry{
		{Name: "content_filter", Config: map[string]any{
			"block_patterns":    []any{"forbidden"},
			"rejection_message": "BLOCKED BY MIDDLEWARE",
		}},
	}
	f.runLive(t, "Please do the forbidden thing right now.")
	if got := finalAssistantText(f); !strings.Contains(got, "BLOCKED BY MIDDLEWARE") {
		t.Errorf("content_filter must short-circuit with the rejection, got %q", got)
	}
}

func TestLiveMiddleware_ResponseFilterTruncates(t *testing.T) {
	f := liveSetup(t)
	f.app.Definition.Runtime.Middleware = []schema.MiddlewareEntry{
		{Name: "response_filter", Config: map[string]any{"max_length": 20}},
	}
	f.runLive(t, "Explain in detail how photosynthesis works, in several sentences.")
	got := finalAssistantText(f)
	if !strings.Contains(got, "[Response truncated]") {
		t.Errorf("response_filter must truncate the real response, got %q", got)
	}
}
