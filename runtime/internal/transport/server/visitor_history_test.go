package server

import (
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
)

func TestVisitorView_AShopPageCustomerReadsTheAnswerNotTheWaitingLine(t *testing.T) {
	msg := func(role, text string, calls ...string) sessionstore.Event {
		return sessionstore.Event{Type: sessionstore.EventAssistantMessage, Message: &sessionstore.MessagePayload{Role: role, Content: text, ToolCallIDs: calls}}
	}
	events := []sessionstore.Event{
		msg("user", "Vous avez des pagnes ?"),
		msg("assistant", "Je regarde ce qu'on a en pagne ce soir.", "c1"),
		{Type: sessionstore.EventToolResult},
		msg("assistant", "Oui, on a du Pagne wax à 25 000 F la pièce."),
	}
	transcript := []sessionstore.Message{
		{Role: "user", Content: "Vous avez des pagnes ?"},
		{Role: "assistant", Content: "Je regarde ce qu'on a en pagne ce soir.", ToolCallIDs: []string{"c1"}},
		{Role: "assistant", Content: "Oui, on a du Pagne wax à 25 000 F la pièce."},
	}
	ev, tr := visitorView(events, transcript)
	if len(ev) != 4 || ev[1].Message.Content != "" || ev[3].Message.Content == "" || events[1].Message.Content == "" {
		t.Fatalf("the waiting line is emptied in the copy, the answer kept: %+v", ev)
	}
	if tr[1].Content != "" || tr[2].Content == "" || tr[0].Content == "" {
		t.Fatalf("the transcript keeps the question and the answer only: %+v", tr)
	}
}
