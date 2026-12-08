package contextcompact

import (
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

func TestEffectiveSummaryAppendsContiguousSegments(t *testing.T) {
	snap := sessionstore.SessionSnapshot{
		ContextCompaction: &sessionstore.ContextCompactionState{CutoffSeq: 30, Summary: FrameSummary("BASE"), Strategy: "truncate", Recover: true, SummarizedSeq: 10},
		SummarySegments: []sessionstore.SummarySegment{
			{FromSeq: 10, ToSeq: 20, Summary: "SEG-A"},
			{FromSeq: 20, ToSeq: 28, Summary: "SEG-B"},
			{FromSeq: 28, ToSeq: 40, Summary: "SEG-C"},
		},
	}
	if _, upTo := EffectiveSummary(snap); upTo != 40 {
		t.Fatalf("a finished segment that reaches past the cutoff still covers its truncated part, got %d", upTo)
	}
	text, upTo := TruncatedSummary(snap)
	if upTo != 28 {
		t.Fatalf("consolidation only merges what was truncated, got coverage %d", upTo)
	}
	for _, want := range []string{"BASE", "SEG-A", "SEG-B"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %s in %q", want, text)
		}
	}
	if strings.Contains(text, "SEG-C") || strings.Count(text, "<recap>") != 1 {
		t.Fatalf("one framed recap without the straddling segment: %q", text)
	}

	snap.SummarySegments = []sessionstore.SummarySegment{{FromSeq: 12, ToSeq: 20, Summary: "GAP"}}
	if _, upTo := EffectiveSummary(snap); upTo != 10 {
		t.Fatalf("a segment after a gap is not applied, got %d", upTo)
	}
}
