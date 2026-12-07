package tui

import (
	"fmt"
	"testing"

	"github.com/fluxrt/fluxrt/clients/cli/internal/client"
	"github.com/fluxrt/fluxrt/clients/cli/internal/theme"
)

func manyMsgs(n int) []client.Message {
	out := make([]client.Message, n)
	for i := range out {
		out[i] = client.Message{Role: "assistant", Content: fmt.Sprintf("message line number %d", i)}
	}
	return out
}

func TestMessages_StickyFollow(t *testing.T) {
	m := NewMessages(theme.Default())
	m.SetSize(40, 5)

	m.SetMessages(manyMsgs(30))
	if !m.AtBottom() {
		t.Fatal("attached: should auto-follow to the bottom")
	}

	m.SetMessages(manyMsgs(40))
	if !m.AtBottom() {
		t.Fatal("attached: new content must keep the view pinned to the bottom")
	}

	m.detached = true
	m.SetMessages(manyMsgs(50))
	if m.AtBottom() {
		t.Fatal("detached: new content must NOT yank the view back to the bottom")
	}

	m.GotoBottom()
	if m.detached {
		t.Fatal("GotoBottom must re-attach (clear detached)")
	}
	m.SetMessages(manyMsgs(60))
	if !m.AtBottom() {
		t.Fatal("re-attached: new content must follow to the bottom again")
	}
}
