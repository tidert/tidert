package routes

import "testing"

func TestMarginOf_AddsUpWithTheRoundedAmountsShown(t *testing.T) {
	billed, upstream := 0.0001275, 0.000102
	if got, want := marginOf(billed, upstream), round6(round6(billed)-round6(upstream)); got != want || got != 0.000026 {
		t.Fatalf("billed %v - upstream %v shows a margin of %v", round6(billed), round6(upstream), got)
	}
}
