package tui

import (
	"regexp"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/clients/cli/internal/client"
	"github.com/fluxrt/fluxrt/clients/cli/internal/theme"
)

var ansiRe = regexp.MustCompile("\x1b\\[[0-9;]*m")

func stripANSI(s string) string { return ansiRe.ReplaceAllString(s, "") }

func TestMessages_CommittedAssistantRenders(t *testing.T) {
	m := NewMessages(theme.Default())
	m.SetSize(80, 20)
	m.SetMessages([]client.Message{
		{Role: "user", Content: "hi", Seq: 1},
		{Role: "assistant", Content: "Hello there", Seq: 2},
	})
	v := m.View()
	if !strings.Contains(v, "Hello") {
		t.Fatalf("committed assistant message not visible in view:\n%q", v)
	}
}

func TestMessages_StreamingThenFinal(t *testing.T) {
	m := NewMessages(theme.Default())
	m.SetSize(80, 20)
	m.SetMessages([]client.Message{{Role: "user", Content: "hi", Seq: 1}})

	m.SetStreaming("Hel")
	m.RefreshRunning()
	if v := m.View(); !strings.Contains(stripANSI(v), "Hel") {
		t.Fatalf("streaming preview not visible:\n%q", v)
	}

	m.SetMessages([]client.Message{
		{Role: "user", Content: "hi", Seq: 1},
		{Role: "assistant", Content: "Hello!", Seq: 2},
	})
	m.SetStreaming("")
	if v := m.View(); !strings.Contains(stripANSI(v), "Hello!") {
		t.Fatalf("final assistant message not visible after stream cleared:\n%q", v)
	}
}
