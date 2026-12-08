package runtime

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

// A single tool result must never be allowed to swallow the context window. A
// 247K-token bash/web/read output entered the history whole and could not be
// compacted (compaction never cuts past the current turn), so the window
// overflowed with no way back. Instead of blindly truncating and losing the
// data, spill the FULL output to a workdir file and leave the model a bounded
// head+tail plus a pointer — the agent reads/greps the file for the rest.
const (
	// Spill when a single tool result's text exceeds this many bytes (~32K
	// tokens). Chosen high enough that ordinary results pass through untouched,
	// low enough that no single result can dominate a 256K-token window.
	toolSpillThresholdBytes = 128 * 1024
	// What stays inline once spilled: enough head to see the shape/status and
	// enough tail to see the outcome, so the agent can keep working or decide to
	// read the file.
	toolSpillHeadBytes = 6 * 1024
	toolSpillTailBytes = 2 * 1024
	// Where full outputs are spooled, relative to the session workdir. The agent
	// reads them with its filesystem tool (workspace is the workdir root).
	toolSpillDir = "tool-output"
)

// spillOversizedToolResult writes an oversized tool result's text to a workdir
// file and returns replacement parts (bounded head+tail + a pointer). Returns
// (parts, false) unchanged when there is nothing to spill: no workdir, the text
// is under the threshold, or the result carries non-text parts (images, blobs,
// diffs) which are handled elsewhere and must not be rewritten here.
func spillOversizedToolResult(workdir, callID, toolName string, parts []sessionstore.MessagePart) ([]sessionstore.MessagePart, bool) {
	workdir = strings.TrimSpace(workdir)
	if workdir == "" || len(parts) == 0 {
		return parts, false
	}
	// Only handle results that are purely text. A mixed result (an image part,
	// a blob, a diff) is left intact — those aren't the unbounded-text problem.
	total := 0
	for _, p := range parts {
		if p.Type != "" && p.Type != "text" {
			return parts, false
		}
		total += len(p.Text)
	}
	if total <= toolSpillThresholdBytes {
		return parts, false
	}

	var b strings.Builder
	b.Grow(total)
	for _, p := range parts {
		b.WriteString(p.Text)
	}
	full := b.String()

	dir := filepath.Join(workdir, toolSpillDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return parts, false // best-effort: keep the original rather than lose data
	}
	name := spillFileName(toolName, callID)
	abs := filepath.Join(dir, name)
	if err := os.WriteFile(abs, []byte(full), 0o644); err != nil {
		return parts, false
	}
	rel := filepath.ToSlash(filepath.Join(toolSpillDir, name))

	head, tail := spillHeadTail(full, toolSpillHeadBytes, toolSpillTailBytes)
	note := fmt.Sprintf(
		"\n\n[… output truncated to save context: %s total. FULL output saved to `%s` — use the read tool (or grep) on that path to get any part you need …]\n\n",
		humanBytes(total), rel,
	)
	return []sessionstore.MessagePart{{Type: "text", Text: head + note + tail}}, true
}

// spillHeadTail keeps the first head and last tail bytes, snapping to UTF-8
// rune boundaries so multi-byte characters are never split.
func spillHeadTail(s string, head, tail int) (string, string) {
	if head < 0 {
		head = 0
	}
	if tail < 0 {
		tail = 0
	}
	if head > len(s) {
		head = len(s)
	}
	for head > 0 && head < len(s) && !utf8Boundary(s[head]) {
		head--
	}
	start := len(s) - tail
	if start < 0 {
		start = 0
	}
	for start > 0 && start < len(s) && !utf8Boundary(s[start]) {
		start++
	}
	return s[:head], s[start:]
}

// utf8Boundary reports whether b is the start of a UTF-8 code point (i.e. not a
// continuation byte 10xxxxxx).
func utf8Boundary(b byte) bool { return b&0xC0 != 0x80 }

func spillFileName(toolName, callID string) string {
	safe := func(s string) string {
		s = strings.TrimSpace(s)
		var out strings.Builder
		for _, r := range s {
			switch {
			case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
				out.WriteRune(r)
			default:
				out.WriteRune('_')
			}
		}
		return out.String()
	}
	t := safe(toolName)
	c := safe(callID)
	if t == "" {
		t = "tool"
	}
	if c == "" {
		c = "output"
	}
	if len(c) > 40 {
		c = c[:40]
	}
	return t + "-" + c + ".txt"
}

func humanBytes(n int) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}
