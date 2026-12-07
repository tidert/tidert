package sessionstore

import (
	"encoding/json"
	"testing"
)

func TestHiddenFromClient(t *testing.T) {
	inject := Event{
		Type: EventSystemMessage,
		Message: &MessagePayload{
			Role:    "system",
			Content: "The user sent a new message while you were working…",
			Extra:   map[string]any{"source": "mid_turn_inject", "position": "append"},
		},
	}
	if !inject.HiddenFromClient() {
		t.Fatal("mid_turn_inject directive must be hidden from the client")
	}

	user := Event{Type: EventUserMessage, Message: &MessagePayload{Role: "user", Content: "hi"}}
	if user.HiddenFromClient() {
		t.Fatal("user messages must reach the client")
	}

	other := Event{Type: EventSystemMessage, Message: &MessagePayload{
		Role: "system", Extra: map[string]any{"source": "mode_switch"},
	}}
	if other.HiddenFromClient() {
		t.Fatal("a mode switch reaches the client (for its mode_id)")
	}

	bare := Event{Type: EventSystemMessage, Message: &MessagePayload{Role: "system"}}
	if !bare.HiddenFromClient() {
		t.Fatal("a system message with no people-facing source must be withheld")
	}
}

func TestHiddenFromClient_AnInternalNoteStaysWithTheAgent(t *testing.T) {
	note := Event{Type: EventUserMessage, Message: &MessagePayload{Role: "user", Content: "[payment reminder: …]", Extra: map[string]any{ExtraInternalNote: true}}}
	raw, err := json.Marshal(note)
	if err != nil {
		t.Fatal(err)
	}
	var back Event
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if !back.HiddenFromClient() {
		t.Fatal("a note the server leaves for the agent never reaches the customer's screen, even read back from the journal")
	}
	if _, ok := back.ClientView(); ok {
		t.Fatal("nor through the live view")
	}
	st := NewSessionState("s")
	applyLocked(st, &back)
	if len(st.Messages) != 1 || !st.Messages[0].Internal || len(ClientMessages(st.Messages)) != 0 {
		t.Fatal("kept in the agent's memory and its snapshots, left out of what the customer reads")
	}
	typed := Event{Type: EventUserMessage, Message: &MessagePayload{Role: "user", Content: "[taille M] svp"}}
	if typed.HiddenFromClient() {
		t.Fatal("what the customer typed always shows, brackets or not")
	}
}

func TestHiddenFromClient_ASilentReplyNeverShows(t *testing.T) {
	for _, s := range []string{"NO_REPLY", " NO_REPLY.", "**NO_REPLY**", "`NO_REPLY`"} {
		if !(Event{Type: EventAssistantMessage, Message: &MessagePayload{Role: "assistant", Content: s}}).HiddenFromClient() {
			t.Fatalf("%q is the agent choosing to say nothing: nothing shows", s)
		}
	}
	if (Event{Type: EventAssistantMessage, Message: &MessagePayload{Role: "assistant", Content: "NO_REPLY needed, here is the link"}}).HiddenFromClient() {
		t.Fatal("a real answer always shows")
	}
	msgs := ClientMessages([]Message{{Role: "assistant", Content: "NO_REPLY"}, {Role: "assistant", Content: "Bonjour"}})
	if len(msgs) != 1 || msgs[0].Content != "Bonjour" {
		t.Fatalf("nor in a snapshot: %v", msgs)
	}
}
