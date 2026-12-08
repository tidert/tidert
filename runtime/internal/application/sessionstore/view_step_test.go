package sessionstore

import "testing"

func TestHistoryEventsCarryTheStepOfEachAnswerPart(t *testing.T) {
	ev := Event{Type: EventAssistantMessage, SessionID: "s", Seq: 7, CorrelationID: "turn", StepID: "turn:s2", Message: &MessagePayload{Role: "assistant", Content: "C'est noté"}}
	if got := eventToHistoryEvent(&ev, true); got.StepID != "turn:s2" {
		t.Fatalf("a reloaded history keeps the step of each part of an answer, like the live stream, so the later parts are not taken for repeats: %+v", got)
	}
}
