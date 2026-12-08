package contextcompact

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

func bigToolResult(seq uint64, callID string, size int) sessionstore.Message {
	body := strings.Repeat("x", size)
	return sessionstore.Message{
		Seq: seq, Role: "tool", ToolCallIDs: []string{callID}, Content: body,
		Parts: []sessionstore.MessagePart{{Type: sessionstore.PartTypeToolResult, ToolResult: &sessionstore.ToolResultSpec{
			ToolCallID: callID,
			Parts:      []sessionstore.MessagePart{{Type: sessionstore.PartTypeText, Text: body}},
		}}},
	}
}

// dh/dt = daemon default head/tail, so tests exercise the real defaults.
func dh() int { _, _, h, _ := ObsDefaultsForTest(); return h }
func dt() int { _, _, _, t := ObsDefaultsForTest(); return t }

// ObsDefaultsForTest exposes the package defaults to the test.
func ObsDefaultsForTest() (int, int, int, int) {
	return defaultObsKeepRecent, defaultObsMinChars, defaultObsHeadChars, defaultObsTailChars
}

func TestMicroCompact_CondensesOldBulkyKeepsRecent(t *testing.T) {
	msgs := []sessionstore.Message{
		bigToolResult(1, "A", 8000),
		msgText(2, "user", "hi"),
		bigToolResult(3, "B", 8000),
		bigToolResult(4, "C", 8000),
	}
	// keepRecent=1: A and B condensed, C (most recent) kept whole.
	out := MicroCompact(msgs, 1, 2500, 0, 0)

	if !isElidedRef(out[0].Content) {
		t.Error("oldest bulky tool result A not condensed")
	}
	if !isElidedRef(out[2].Content) {
		t.Error("bulky tool result B not condensed")
	}
	if isElidedRef(out[3].Content) {
		t.Error("most-recent tool result C must stay full")
	}
	// Structure preserved: the tool_call pairing survives condensation.
	if out[0].Parts[0].ToolResult == nil || out[0].Parts[0].ToolResult.ToolCallID != "A" {
		t.Error("condense must preserve the tool_call pairing (ToolCallID)")
	}
	// Drastic reduction: 8000 -> ~head+tail+marker, well under the original.
	if got := len(out[0].Parts[0].ToolResult.Parts[0].Text); got >= 8000 || got > dh()+dt()+400 {
		t.Errorf("condensed text not reduced enough: %d chars", got)
	}
}

func TestMicroCompact_KeepsSmall(t *testing.T) {
	msgs := []sessionstore.Message{
		bigToolResult(1, "A", 100), bigToolResult(2, "B", 100), bigToolResult(3, "C", 100),
	}
	out := MicroCompact(msgs, 0, 2500, 0, 0)
	for i := range out {
		if isElidedRef(out[i].Content) {
			t.Errorf("small tool result %d was condensed", i)
		}
	}
}

func TestMicroCompact_DoesNotMutateInput(t *testing.T) {
	orig := bigToolResult(1, "A", 8000)
	origBody := orig.Content
	origPartText := orig.Parts[0].ToolResult.Parts[0].Text
	msgs := []sessionstore.Message{orig, bigToolResult(2, "B", 100)}
	_ = MicroCompact(msgs, 0, 2500, 0, 0)
	if msgs[0].Content != origBody {
		t.Error("input Content was mutated")
	}
	if msgs[0].Parts[0].ToolResult.Parts[0].Text != origPartText {
		t.Error("input ToolResult parts were mutated")
	}
}

func TestMicroCompact_PreservesError(t *testing.T) {
	m := bigToolResult(1, "A", 8000)
	m.Parts[0].ToolResult.Error = "boom"
	out := MicroCompact([]sessionstore.Message{m, bigToolResult(2, "B", 100)}, 0, 2500, 0, 0)
	if out[0].Parts[0].ToolResult.Error != "boom" {
		t.Error("error signal lost on condense")
	}
	if out[0].Parts[0].ToolResult.ToolCallID != "A" {
		t.Error("ToolCallID lost on condense")
	}
}

func TestMicroCompact_IgnoresNonToolMessages(t *testing.T) {
	big := strings.Repeat("y", 8000)
	msgs := []sessionstore.Message{msgText(1, "user", big), msgText(2, "assistant", big)}
	out := MicroCompact(msgs, 0, 2500, 0, 0)
	for i := range out {
		if isElidedRef(out[i].Content) {
			t.Errorf("non-tool message %d was condensed", i)
		}
	}
}

func TestMicroCompact_NoToolResultsIsNoOp(t *testing.T) {
	msgs := []sessionstore.Message{msgText(1, "user", "a"), msgText(2, "assistant", "b")}
	out := MicroCompact(msgs, 1, 2500, 0, 0)
	if len(out) != len(msgs) {
		t.Fatal("length changed")
	}
}

// ── condenseText ────────────────────────────────────────────────────────────

func TestCondenseText_HeadTailAndMarker(t *testing.T) {
	s := strings.Repeat("H", 1000) + strings.Repeat("M", 5000) + strings.Repeat("T", 1000)
	got := condenseText(s, 200, 100)
	if !strings.HasPrefix(got, strings.Repeat("H", 200)) {
		t.Error("head not preserved")
	}
	if !strings.HasSuffix(got, strings.Repeat("T", 100)) {
		t.Error("tail not preserved")
	}
	if !strings.Contains(got, condenseMarker) {
		t.Error("marker missing")
	}
	if len(got) >= len(s) {
		t.Errorf("not reduced: %d >= %d", len(got), len(s))
	}
}

func TestCondenseText_ShortUnchanged(t *testing.T) {
	s := "short output"
	if got := condenseText(s, 200, 100); got != s {
		t.Errorf("short text changed: %q", got)
	}
}

func TestCondenseText_UTF8Safe(t *testing.T) {
	// Mix of multi-byte runes (accents + emoji); cutting on byte offsets would
	// corrupt these — condenseText must cut on rune boundaries.
	s := strings.Repeat("é", 500) + strings.Repeat("🚀", 500) + strings.Repeat("ç", 500)
	got := condenseText(s, 100, 50)
	if !utf8.ValidString(got) {
		t.Fatal("condensed text is not valid UTF-8 (a rune was split)")
	}
	if !strings.Contains(got, condenseMarker) {
		t.Error("marker missing")
	}
}

func TestCondenseText_Idempotent(t *testing.T) {
	s := strings.Repeat("z", 5000)
	once := condenseText(s, 200, 100)
	twice := condenseText(once, 200, 100)
	if once != twice {
		t.Error("condenseText not idempotent — re-condensing changed the result")
	}
}

func TestResolveObsParams_DefaultsAndOverrides(t *testing.T) {
	kr, mc, hc, tc := ResolveObsParams(0, 0, 0, 0)
	dkr, dmc, dhc, dtc := ObsDefaultsForTest()
	if kr != dkr || mc != dmc || hc != dhc || tc != dtc {
		t.Errorf("zeros should map to defaults, got %d/%d/%d/%d", kr, mc, hc, tc)
	}
	kr, mc, hc, tc = ResolveObsParams(5, 1000, 300, 150)
	if kr != 5 || mc != 1000 || hc != 300 || tc != 150 {
		t.Errorf("explicit values should pass through, got %d/%d/%d/%d", kr, mc, hc, tc)
	}
}
