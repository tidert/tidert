package llm

import (
	"crypto/rand"
	"encoding/hex"
	"strings"

	"github.com/tidert/tidert/runtime/internal/infrastructure/llm/toolcall"
)

func NormalizeTextToolCalls(r *ChatResponse) {
	if r == nil {
		return
	}
	r.Content = stripFieldLabel(r.Content)
	if len(r.ToolCalls) > 0 || r.Content == "" {
		return
	}
	res := toolcall.Extract(r.Content)
	if !res.Matched() {
		return
	}
	calls := make([]ChatToolCall, 0, len(res.Calls))
	for _, c := range res.Calls {
		calls = append(calls, ChatToolCall{
			ID:        newToolCallID(),
			Type:      "function",
			Name:      c.Name,
			Arguments: c.Arguments,
		})
	}
	r.ToolCalls = calls
	r.Content = res.Cleaned
}

func newToolCallID() string {
	var b [9]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "call_text"
	}
	return "call_" + hex.EncodeToString(b[:])
}

// Some models open their answer with the name of the message field they were
// trained on ("content: Bonjour…"); the user must never see it.
func stripFieldLabel(s string) string {
	t := strings.TrimLeft(s, " \t\r\n")
	if len(t) >= 8 && strings.EqualFold(t[:8], "content:") {
		return strings.TrimLeft(t[8:], " \t")
	}
	return s
}
