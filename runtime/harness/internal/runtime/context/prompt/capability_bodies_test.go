package prompt_test

import (
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime/context/prompt"
)

func TestCapabilityBodiesSection_Renders(t *testing.T) {
	s := prompt.CapabilityBodiesSection{}
	if got := s.Render(prompt.PromptContext{}); got != "" {
		t.Fatalf("empty want empty, got %q", got)
	}
	out := s.Render(prompt.PromptContext{
		CapabilityBodies: []prompt.CapabilityBody{
			{Name: "git_review", Body: "# Review\nCheck diffs."},
		},
	})
	if !strings.Contains(out, "## Available capabilities") {
		t.Fatalf("missing heading: %s", out)
	}
	if !strings.Contains(out, "### git_review") {
		t.Fatalf("missing skill heading: %s", out)
	}
	if !strings.Contains(out, "Check diffs.") {
		t.Fatalf("missing body: %s", out)
	}
}
