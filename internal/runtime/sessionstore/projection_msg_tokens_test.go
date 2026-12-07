package sessionstore

import "testing"

// A session's total is the sum of its per-message counts, so a count must land
// on the right message and survive everything that follows.
func TestMessageTokens_LandsOnTheMessage(t *testing.T) {
	s := NewSessionState("s1")
	Apply(s, &Event{Seq: 1, Type: EventUserMessage, SessionID: "s1",
		Message: &MessagePayload{Role: "user", Content: "bonjour"}})
	Apply(s, &Event{Seq: 2, Type: EventAssistantMessage, SessionID: "s1",
		Message: &MessagePayload{Role: "assistant", Content: "salut"}})

	Apply(s, &Event{Seq: 3, Type: EventMessageTokens, SessionID: "s1",
		MsgTokens: &MessageTokensPayload{Seq: 2, Tokens: 42, Model: "mimo-v2.5"}})

	if len(s.Messages) != 2 {
		t.Fatalf("messages: %d", len(s.Messages))
	}
	if s.Messages[0].Tokens != 0 {
		t.Errorf("first message must be untouched: %d", s.Messages[0].Tokens)
	}
	if s.Messages[1].Tokens != 42 || s.Messages[1].TokensModel != "mimo-v2.5" {
		t.Errorf("count did not land: %d / %q", s.Messages[1].Tokens, s.Messages[1].TokensModel)
	}
}

func TestMessageTokens_UnknownSeqIsIgnored(t *testing.T) {
	s := NewSessionState("s1")
	Apply(s, &Event{Seq: 1, Type: EventUserMessage, SessionID: "s1",
		Message: &MessagePayload{Role: "user", Content: "bonjour"}})
	Apply(s, &Event{Seq: 2, Type: EventMessageTokens, SessionID: "s1",
		MsgTokens: &MessageTokensPayload{Seq: 999, Tokens: 7, Model: "m"}})
	if s.Messages[0].Tokens != 0 {
		t.Fatalf("a count for a message we do not have must change nothing")
	}
}

func TestMessageTokens_StaysOffTheClientStream(t *testing.T) {
	ev := Event{Type: EventMessageTokens, MsgTokens: &MessageTokensPayload{Seq: 1}}
	if !ev.HiddenFromClient() {
		t.Fatal("bookkeeping must not reach the client as its own row")
	}
}
