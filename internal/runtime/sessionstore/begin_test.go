package sessionstore

import (
	"context"
	"testing"
)

func TestBegin_ANewSessionStartsEmptyAndIsKept(t *testing.T) {
	b := newFirstMsgBus(t)
	b.Begin("fresh")
	if _, err := b.AppendDurable(context.Background(), Event{Type: EventSessionStarted, SessionID: "fresh", AppID: "a", UserID: "u"}); err != nil {
		t.Fatal(err)
	}
	b.Begin("fresh")
	st, err := b.State("fresh")
	if err != nil {
		t.Fatal(err)
	}
	if st.Snapshot().AppID != "a" {
		t.Fatal("a second Begin replaced the session it had started")
	}
	if seq, err := b.AppendDurable(context.Background(), Event{Type: EventUserMessage, SessionID: "fresh", Message: &MessagePayload{Role: "user", Content: "hi"}}); err != nil || seq != 2 {
		t.Fatalf("the events of a begun session are numbered from 1: seq=%d err=%v", seq, err)
	}
}
