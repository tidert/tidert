package contextcompact

import "github.com/fluxrt/fluxrt/runtime/internal/runtime/sessionstore"

// SafeSplitIndexBudget returns the cut index (messages before it are dropped/
// summarised, from it kept) that fits the kept tail within tokenBudget. The
// budget is the primary constraint — it drops as much as needed to honour the
// target — while keepRecent is only a MINIMUM comfort (keep at least the last
// keepRecent messages) that the budget may exceed but the split never keeps
// FEWER than. The cut only ever moves EARLIER (keeps more) to avoid leaving an
// orphaned tool result with no matching call, never later, so the tail stays a
// valid, self-contained transcript.
func SafeSplitIndexBudget(msgs []sessionstore.Message, keepRecent, tokenBudget int) int {
	n := len(msgs)
	if n == 0 {
		return 0
	}
	if tokenBudget <= 0 {
		return SafeSplitIndex(msgs, keepRecent)
	}

	// Walk back from the end, keeping messages until the budget is spent.
	acc := 0
	cut := 0
	for i := n - 1; i >= 0; i-- {
		t := msgs[i].Tokens
		if acc+t > tokenBudget && i < n-1 {
			cut = i + 1
			break
		}
		acc += t
	}

	// Comfort floor: never keep fewer than keepRecent messages, UNLESS that
	// would blow the budget wide open. We only pull the cut earlier for the
	// floor when the extra messages are small enough not to dwarf the budget —
	// a huge recent message must still be dropped (that's the whole point).
	if keepRecent > 0 {
		floorCut := n - keepRecent
		if floorCut < 0 {
			floorCut = 0
		}
		if floorCut < cut && sumTokensRange(msgs, floorCut, cut) <= tokenBudget {
			cut = floorCut
		}
	}

	// Structural safety: never start the kept tail on an orphaned tool result
	// (a result whose tool_call is before the cut). Move the cut EARLIER until
	// the tail is self-contained.
	for cut > 0 && hasOrphanToolResult(msgs[cut:]) {
		cut--
	}
	return cut
}

func sumTokensRange(msgs []sessionstore.Message, from, to int) int {
	s := 0
	for i := from; i < to && i < len(msgs); i++ {
		s += msgs[i].Tokens
	}
	return s
}

func TruncateBudget(msgs []sessionstore.Message, keepRecent, tokenBudget int, goal string) Result {
	cut := SafeSplitIndexBudget(msgs, keepRecent, tokenBudget)
	if cut == 0 {
		return Result{Messages: msgs, Dropped: 0, Strategy: StrategyTruncate}
	}
	recap := BuildReminder(msgs[:cut], goal)
	return Result{
		Messages:  prependSystem(recap, msgs[cut:]),
		Dropped:   cut,
		CutoffSeq: msgs[cut-1].Seq,
		Summary:   recap,
		Strategy:  StrategyTruncate,
	}
}
