package contextcompact

import (
	"fmt"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

// MicroCompact applies observation masking to the LLM view: every tool result
// older than the last keepRecentResults, and at least minBytes long, has its
// verbose text condensed to headRunes+tailRunes (see condenseToolResult) — the
// agent still sees each old result's start and end, plus its full reasoning and
// the tool-call structure, so it keeps working coherently. Pure function over a
// copy; the durable history is untouched. headRunes/tailRunes<=0 fall back to
// the package defaults.
func MicroCompact(msgs []sessionstore.Message, keepRecentResults, minBytes, headRunes, tailRunes int) []sessionstore.Message {
	if keepRecentResults < 0 {
		keepRecentResults = 0
	}
	if minBytes <= 0 {
		minBytes = defaultObsMinChars
	}
	if headRunes <= 0 {
		headRunes = defaultObsHeadChars
	}
	if tailRunes <= 0 {
		tailRunes = defaultObsTailChars
	}

	var resultIdx []int
	for i := range msgs {
		if isToolResultMessage(msgs[i]) {
			resultIdx = append(resultIdx, i)
		}
	}
	condenseBefore := len(resultIdx) - keepRecentResults
	if condenseBefore <= 0 {
		return msgs
	}

	toCondense := make(map[int]struct{})
	for k := 0; k < condenseBefore; k++ {
		i := resultIdx[k]
		if toolResultTextLen(msgs[i]) >= minBytes {
			toCondense[i] = struct{}{}
		}
	}
	if len(toCondense) == 0 {
		return msgs
	}

	out := make([]sessionstore.Message, len(msgs))
	copy(out, msgs)
	for i := range out {
		if _, ok := toCondense[i]; !ok {
			continue
		}
		out[i] = condenseToolResult(out[i], headRunes, tailRunes)
	}
	return out
}

// Daemon defaults for observation masking when the app YAML doesn't set them.
// Tuned to cut hard while still handing the agent enough to continue: keep the
// 3 most recent results whole, condense older ones over ~2.5k chars down to a
// ~1.2k head + ~0.6k tail.
const (
	defaultObsKeepRecent = 3
	defaultObsMinChars   = 2500
	defaultObsHeadChars  = 1200
	defaultObsTailChars  = 600
)

// ResolveObsParams turns raw (possibly-zero) YAML values into concrete masking
// parameters, filling each zero with the daemon default. Both the LLM view and
// the background recompute call this with the SAME app config, so the gauge and
// what the model actually receives never diverge.
func ResolveObsParams(keepRecent, minChars, headChars, tailChars int) (int, int, int, int) {
	if keepRecent <= 0 {
		keepRecent = defaultObsKeepRecent
	}
	if minChars <= 0 {
		minChars = defaultObsMinChars
	}
	if headChars <= 0 {
		headChars = defaultObsHeadChars
	}
	if tailChars <= 0 {
		tailChars = defaultObsTailChars
	}
	return keepRecent, minChars, headChars, tailChars
}

func isToolResultMessage(m sessionstore.Message) bool {
	if m.Role == "tool" {
		return true
	}
	for _, p := range m.Parts {
		if p.Type == sessionstore.PartTypeToolResult && p.ToolResult != nil {
			return true
		}
	}
	return false
}

func toolResultTextLen(m sessionstore.Message) int {
	n := 0
	sawPart := false
	for _, p := range m.Parts {
		if p.Type == sessionstore.PartTypeToolResult && p.ToolResult != nil {
			for _, rp := range p.ToolResult.Parts {
				if rp.Type == sessionstore.PartTypeText {
					n += len(rp.Text)
					sawPart = true
				}
			}
		}
	}
	if !sawPart {
		return len(m.Content)
	}
	return n
}

func elideToolResult(m sessionstore.Message) sessionstore.Message {
	ref := fmt.Sprintf("[tool output elided to save context — %d chars. Re-run the tool if you need it again.]", toolResultTextLen(m))
	out := m
	out.Content = ref
	if len(m.Parts) > 0 {
		parts := make([]sessionstore.MessagePart, len(m.Parts))
		copy(parts, m.Parts)
		for i := range parts {
			if parts[i].Type == sessionstore.PartTypeToolResult && parts[i].ToolResult != nil {
				tr := *parts[i].ToolResult
				tr.Parts = []sessionstore.MessagePart{{Type: sessionstore.PartTypeText, Text: ref}}
				parts[i].ToolResult = &tr
			} else if parts[i].Type == sessionstore.PartTypeText {
				parts[i].Text = ref
			}
		}
		out.Parts = parts
	} else {
		out.Parts = []sessionstore.MessagePart{{Type: sessionstore.PartTypeText, Text: ref}}
	}
	return out
}

func isElidedRef(s string) bool {
	return strings.HasPrefix(s, "[tool output elided to save context") ||
		strings.Contains(s, condenseMarker)
}

// condenseMarker is the sentinel injected between the kept head and tail of a
// condensed tool result, so a re-condense is idempotent and callers can detect
// an already-condensed result.
const condenseMarker = "chars omitted for context compaction"

// condenseText keeps the first headRunes and last tailRunes of s, replacing the
// middle with a clear marker. Observation masking that still hands the agent the
// beginning (status/shape of the result) and the end (final outcome) — enough to
// keep working — while cutting the verbose middle. Rune-safe: never splits a
// multi-byte character. Returns s unchanged when it's already short enough or
// already condensed.
func condenseText(s string, headRunes, tailRunes int) string {
	if headRunes < 0 {
		headRunes = 0
	}
	if tailRunes < 0 {
		tailRunes = 0
	}
	if strings.Contains(s, condenseMarker) {
		return s
	}
	r := []rune(s)
	if len(r) <= headRunes+tailRunes {
		return s
	}
	omitted := len(r) - headRunes - tailRunes
	head := string(r[:headRunes])
	tail := string(r[len(r)-tailRunes:])
	return head +
		fmt.Sprintf("\n\n[… %d %s — re-run the tool if you need the full output …]\n\n", omitted, condenseMarker) +
		tail
}

// condenseToolResult shrinks the verbose text of a tool result to head+tail,
// preserving the message's full structure (role, tool-call linkage, part types)
// so the tool_call↔tool_result pairing is never broken — no orphaned results,
// no API rejection. Only the text payload is trimmed.
func condenseToolResult(m sessionstore.Message, headRunes, tailRunes int) sessionstore.Message {
	out := m
	if len(m.Parts) > 0 {
		parts := make([]sessionstore.MessagePart, len(m.Parts))
		copy(parts, m.Parts)
		for i := range parts {
			switch {
			case parts[i].Type == sessionstore.PartTypeToolResult && parts[i].ToolResult != nil:
				tr := *parts[i].ToolResult
				if len(tr.Parts) > 0 {
					trParts := make([]sessionstore.MessagePart, len(tr.Parts))
					copy(trParts, tr.Parts)
					for j := range trParts {
						if trParts[j].Type == sessionstore.PartTypeText {
							trParts[j].Text = condenseText(trParts[j].Text, headRunes, tailRunes)
						}
					}
					tr.Parts = trParts
				}
				parts[i].ToolResult = &tr
			case parts[i].Type == sessionstore.PartTypeText:
				parts[i].Text = condenseText(parts[i].Text, headRunes, tailRunes)
			}
		}
		out.Parts = parts
	}
	if out.Content != "" {
		out.Content = condenseText(out.Content, headRunes, tailRunes)
	}
	return out
}
