package llm

import "testing"

// A turn makes several model calls (one per tool round, then the answer): its cost is the sum of all of them, not the last
// call's (a host app in staging and production, 1 Dec: 3 to 6 calls per turn, only the last one logged).
func TestUsage_PlusAddsEveryCountOfATurn(t *testing.T) {
	turn := Usage{}.Plus(Usage{PromptTokens: 40_000, CompletionTokens: 120, ReasoningTokens: 80, TotalTokens: 40_120, CacheReadTokens: 30_000, CacheWriteTokens: 9_000})
	turn = turn.Plus(Usage{PromptTokens: 52_000, CompletionTokens: 300, ReasoningTokens: 0, TotalTokens: 52_300, CacheReadTokens: 39_000, CacheWriteTokens: 12_000})
	want := Usage{PromptTokens: 92_000, CompletionTokens: 420, ReasoningTokens: 80, TotalTokens: 92_420, CacheReadTokens: 69_000, CacheWriteTokens: 21_000}
	if turn != want {
		t.Fatalf("turn usage %+v, want %+v", turn, want)
	}
}
