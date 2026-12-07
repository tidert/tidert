package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/clients/cli/internal/theme"
)

func TestStreamingToolLine_UsesChipVerb(t *testing.T) {
	m := NewMessages(theme.Default())
	m.SetSize(60, 10)

	if got := m.StreamingToolLine("shell.bash", 0); !strings.Contains(got, "$") {
		t.Fatalf("shell tool streaming line should show the $ verb: %q", got)
	}
	if got := m.StreamingToolLine("filesystem.read", 0); !strings.Contains(got, "Read") {
		t.Fatalf("read tool streaming line should show the Read verb: %q", got)
	}

	line := m.StreamingToolLine("filesystem.read", 0)
	if !strings.Contains(line, "…") || strings.Contains(line, "▸") {
		t.Fatalf("streaming line should end in … and carry no caret: %q", line)
	}

	if strings.Contains(line, "tok") {
		t.Fatalf("streaming line must NOT show a per-line token count: %q", line)
	}
}

func TestRenderStreaming_AdaptiveCacheReuseThenRecompute(t *testing.T) {
	m := &Messages{theme: theme.Default(), width: 80}

	first := m.renderStreaming("# Title\n\nfirst body", 80)
	if first == "" {
		t.Fatal("first render empty")
	}

	cached := m.renderStreaming("# Title\n\nfirst body, now much longer with more text", 80)
	if cached != first {
		t.Fatal("expected cached reuse within cooldown, got a fresh render")
	}

	m.streamRenderAt = m.streamRenderAt.Add(-2 * time.Second)
	fresh := m.renderStreaming("# Title\n\nfirst body, now much longer with more text", 80)
	if fresh == first {
		t.Fatal("expected a fresh render after the cooldown elapsed")
	}
}

func TestRenderStreaming_WidthChangeInvalidatesCache(t *testing.T) {
	m := &Messages{theme: theme.Default(), width: 80}
	first := m.renderStreaming("# Title\n\nbody text here", 80)
	m.width = 50
	resized := m.renderStreaming("# Title\n\nbody text here", 50)
	if resized == first {
		t.Fatal("expected re-render at the new width, got the old-width cache")
	}
}
