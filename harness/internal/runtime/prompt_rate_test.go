package runtime

import (
	"strings"
	"testing"

	"github.com/tidert/tidert/runtime/pkg/harness/sessionstore"
)

// After a compaction or a condensing, pieces leave the view and the provider's count of the last request no longer
// describes it. The pieces left are measured at the rate the provider's counts have shown, not at a token per byte.
func TestPromptLedger_PiecesThatLeaveTheViewDoNotBringBackTheByteBound(t *testing.T) {
	l := &promptLedger{margin: DefaultPromptRateMargin, prior: DefaultMessageFramePrior}
	var msgs []sessionstore.Message
	for i := 1; i <= 40; i++ {
		role := "user"
		if i%2 == 0 {
			role = "assistant"
		}
		msgs = append(msgs, sessionstore.Message{Seq: uint64(i), Role: role, Parts: []sessionstore.MessagePart{{Type: sessionstore.PartTypeText, Text: strings.Repeat("word ", 400)}}})
	}
	fixed := []promptPiece{textPiece("system prompt")}
	sent := l.measure(fixed, msgs)
	real := (sent.known + sent.unknown) / 4
	l.learn(sent, real)
	if got := l.measure(fixed, msgs).total(); got != real {
		t.Fatalf("the same request is measured at the provider's count %d, got %d", real, got)
	}
	recap := sessionstore.Message{Role: "system", Parts: []sessionstore.MessagePart{{Type: sessionstore.PartTypeText, Text: "recap of the first 34 messages"}}}
	after := append([]sessionstore.Message{recap}, msgs[34:]...)
	m := l.measure(fixed, after)
	sixReal := real * 6 / 40
	if m.total() < sixReal || m.total() > sixReal*3/2 {
		t.Fatalf("6 messages of 40 really take about %d tokens; measured %d", sixReal, m.total())
	}
}
