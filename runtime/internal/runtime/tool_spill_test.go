package runtime

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

func TestSpill_SmallResultUntouched(t *testing.T) {
	wd := t.TempDir()
	parts := []sessionstore.MessagePart{{Type: "text", Text: "small output"}}
	got, spilled := spillOversizedToolResult(wd, "c1", "bash", parts)
	if spilled {
		t.Fatal("small result must not spill")
	}
	if len(got) != 1 || got[0].Text != "small output" {
		t.Fatalf("small result must pass through unchanged, got %+v", got)
	}
}

func TestSpill_OversizedSpillsToFileWithPointer(t *testing.T) {
	wd := t.TempDir()
	big := strings.Repeat("A", toolSpillThresholdBytes+50_000)
	parts := []sessionstore.MessagePart{{Type: "text", Text: big}}

	got, spilled := spillOversizedToolResult(wd, "call-xyz", "web.fetch", parts)
	if !spilled {
		t.Fatal("oversized result must spill")
	}
	if len(got) != 1 || got[0].Type != "text" {
		t.Fatalf("spilled result must be one text part, got %+v", got)
	}
	inline := got[0].Text
	// Inline stays far smaller than the original.
	if len(inline) >= len(big) {
		t.Fatalf("inline (%d) must be much smaller than original (%d)", len(inline), len(big))
	}
	// It must point the agent at the file with a readable relative path.
	if !strings.Contains(inline, "tool-output/") || !strings.Contains(inline, "read tool") {
		t.Fatalf("inline must point to the spilled file + read tool, got: %q", inline[:min(200, len(inline))])
	}
	// The FULL output must be on disk, byte-for-byte.
	matches, _ := filepath.Glob(filepath.Join(wd, toolSpillDir, "web.fetch-call-xyz.txt"))
	if len(matches) != 1 {
		t.Fatalf("expected one spilled file, got %v", matches)
	}
	data, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatalf("read spilled file: %v", err)
	}
	if string(data) != big {
		t.Fatalf("spilled file must hold the full original output (%d bytes, got %d)", len(big), len(data))
	}
}

func TestSpill_NoWorkdirNoSpill(t *testing.T) {
	big := strings.Repeat("B", toolSpillThresholdBytes+1000)
	parts := []sessionstore.MessagePart{{Type: "text", Text: big}}
	got, spilled := spillOversizedToolResult("", "c1", "bash", parts)
	if spilled {
		t.Fatal("no workdir → cannot spill (must keep data inline, never lose it)")
	}
	if len(got) != 1 || got[0].Text != big {
		t.Fatal("without a workdir the original must be preserved unchanged")
	}
}

func TestSpill_NonTextPartsSkipped(t *testing.T) {
	wd := t.TempDir()
	big := strings.Repeat("C", toolSpillThresholdBytes+1000)
	// A mixed result (text + image) is handled elsewhere; never rewrite it.
	parts := []sessionstore.MessagePart{
		{Type: "text", Text: big},
		{Type: "image", Text: ""},
	}
	_, spilled := spillOversizedToolResult(wd, "c1", "bash", parts)
	if spilled {
		t.Fatal("results with non-text parts must be left intact")
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
