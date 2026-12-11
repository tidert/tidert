package render

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/tidert/tidert/clients/cli/internal/theme"
)

func TestMarkdown_WrapsWideCodeBlock(t *testing.T) {
	const width = 40
	wide := strings.Repeat("─", 200)
	md := "text before\n\n```\n" + wide + "\n```\n\ntext after"
	out := Markdown(md, width, theme.Default(), "")
	for _, ln := range strings.Split(out, "\n") {
		if w := ansi.StringWidth(ln); w > width {
			t.Fatalf("rendered line exceeds width %d (got %d): %q", width, w, ansi.Strip(ln))
		}
	}
}

func TestMarkdown_BakesBackgroundIntoAnsi(t *testing.T) {
	out := Markdown("hello **world**", 40, theme.Default(), "#101010")
	if !strings.Contains(out, "48;2;16;16;16") {
		t.Fatalf("background not baked into rendered ANSI: %q", out)
	}

	plain := Markdown("hello **world**", 40, theme.Default(), "")
	if strings.Contains(plain, "48;2;16;16;16") {
		t.Fatalf("unexpected background escape when bg empty: %q", plain)
	}
}

func TestWrapCodeFences_LeavesProseAndShortCode(t *testing.T) {
	md := "a short paragraph that glamour will wrap itself\n\n```\nshort()\n```"
	if got := wrapCodeFences(md, 40); got != md {
		t.Fatalf("short content should be unchanged:\n%q", got)
	}
}
