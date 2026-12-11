package contextcompact

import (
	"strings"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
)

func EffectiveSummary(snap sessionstore.SessionSnapshot) (string, uint64) {
	return effectiveSummary(snap, false)
}

func TruncatedSummary(snap sessionstore.SessionSnapshot) (string, uint64) {
	return effectiveSummary(snap, true)
}

func effectiveSummary(snap sessionstore.SessionSnapshot, onlyTruncated bool) (string, uint64) {
	cc := snap.ContextCompaction
	if cc == nil {
		return "", 0
	}
	upTo := cc.SummarizedUpTo()
	var parts []string
	if base := strings.TrimSpace(unframeHandoff(cc.Summary)); base != "" {
		parts = append(parts, base)
	}
	extended := false
	for _, seg := range snap.SummarySegments {
		if seg.FromSeq > upTo || seg.ToSeq <= upTo {
			continue
		}
		if onlyTruncated && seg.ToSeq > cc.CutoffSeq {
			break
		}
		if t := strings.TrimSpace(seg.Summary); t != "" {
			parts = append(parts, t)
		}
		upTo = seg.ToSeq
		extended = true
	}
	if !extended {
		return cc.Summary, upTo
	}
	return frameHandoff(strings.Join(parts, "\n\n")), upTo
}

func FrameSummary(recap string) string {
	return frameHandoff(recap)
}
