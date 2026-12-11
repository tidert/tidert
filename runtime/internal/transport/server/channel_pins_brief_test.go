package server

import (
	"strings"
	"testing"

	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

func TestChannelPinsBrief(t *testing.T) {
	if got := channelPinsBrief("chan", nil); got != "" {
		t.Fatalf("no pins → %q", got)
	}
	got := channelPinsBrief("chan", []models.MessagePin{
		{MessageID: "chan:7", Author: "lina", Text: "Livraison le\n vendredi, pas avant."},
		{MessageID: "other:3", Author: "Alex Martin", Text: "Budget 500 €"},
		{MessageID: "chan:9", Author: "dan", Text: "   "},
	})
	for _, want := range []string{"# Pinned in this channel", "- @lina: Livraison le vendredi, pas avant. [m:7]\n", "- Alex Martin: Budget 500 €\n"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "@dan") {
		t.Fatalf("an empty pin must be skipped:\n%s", got)
	}
}
