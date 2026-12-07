package server

import (
	"fmt"
	"strings"
	"testing"
)

func TestBuildSummarizerPrompt_StatesScaledBudget(t *testing.T) {
	for _, tc := range []struct {
		maxTokens int
		wantWords int
	}{
		{maxTokens: 2048, wantWords: 1433},
		{maxTokens: 400, wantWords: 280},
		{maxTokens: 100, wantWords: 80},
		{maxTokens: 0, wantWords: 80},
	} {
		p := buildSummarizerPrompt(tc.maxTokens)
		if !strings.Contains(p, fmt.Sprintf("about %d words", tc.wantWords)) {
			t.Errorf("maxTokens=%d: prompt missing %q\n%s", tc.maxTokens, fmt.Sprintf("about %d words", tc.wantWords), p)
		}
	}
}

func TestBuildSummarizerPrompt_KeepsStructureAndPriority(t *testing.T) {
	p := buildSummarizerPrompt(2048)
	for _, want := range []string{
		"KEY FACTS:", "MISSION:", "TASK & PLAN:", "PROGRESS:", "FILES & ARTIFACTS:", "OPEN ITEMS:", "PITFALLS:",
		"LENGTH BUDGET:", "never cut off mid-sentence",
		"VERBATIM",
		"MISSION, OPEN ITEMS and the immediate next step",
		"MERGE it with the newer messages",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt missing %q", want)
		}
	}
}
