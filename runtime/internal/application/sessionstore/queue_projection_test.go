package sessionstore_test

import (
	"reflect"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

func apply(s *sessionstore.SessionState, evs ...sessionstore.Event) {
	for i := range evs {
		if evs[i].TsUnixNano == 0 {
			evs[i].TsUnixNano = int64(i + 1)
		}
		sessionstore.Apply(s, &evs[i])
	}
}

func queued(id, cid, msg string) sessionstore.Event {
	return sessionstore.Event{
		Type:  sessionstore.EventMessageQueued,
		Queue: &sessionstore.QueuePayload{ID: id, CorrelationID: cid, Message: msg},
	}
}

func TestQueue_FIFOAndPositions(t *testing.T) {
	s := sessionstore.NewSessionState("s1")
	apply(s, queued("q1", "c1", "un"), queued("q2", "c2", "deux"), queued("q3", "c3", "trois"))

	if len(s.Queue) != 3 {
		t.Fatalf("len = %d, want 3", len(s.Queue))
	}
	for i, want := range []struct {
		msg string
		pos int
	}{{"un", 1}, {"deux", 2}, {"trois", 3}} {
		if s.Queue[i].Message != want.msg || s.Queue[i].Position != want.pos {
			t.Errorf("row %d = (%q, pos %d), want (%q, pos %d)",
				i, s.Queue[i].Message, s.Queue[i].Position, want.msg, want.pos)
		}
		if s.Queue[i].Status != "queued" {
			t.Errorf("row %d status = %q, want queued", i, s.Queue[i].Status)
		}
	}
}

func TestQueue_StartedRemovesRowAndRenumbers(t *testing.T) {
	s := sessionstore.NewSessionState("s1")
	apply(s, queued("q1", "c1", "un"), queued("q2", "c2", "deux"))

	apply(s, sessionstore.Event{Type: sessionstore.EventMessageStarted, CorrelationID: "c1"})
	if len(s.Queue) != 1 || s.Queue[0].CorrelationID != "c2" {
		t.Fatalf("after started: %+v, want only c2 left", s.Queue)
	}
	if s.Queue[0].Position != 1 {
		t.Errorf("pending row position = %d, want 1", s.Queue[0].Position)
	}

	apply(s, sessionstore.Event{Type: sessionstore.EventMessageDone, CorrelationID: "c1"})
	if len(s.Queue) != 1 || s.Queue[0].CorrelationID != "c2" {
		t.Fatalf("after done: %+v", s.Queue)
	}
}

func TestQueue_CancelByIDAndByCorrelation(t *testing.T) {
	s := sessionstore.NewSessionState("s1")
	apply(s, queued("q1", "c1", "un"), queued("q2", "c2", "deux"), queued("q3", "c3", "trois"))

	apply(s, sessionstore.Event{
		Type:  sessionstore.EventMessageCancelled,
		Queue: &sessionstore.QueuePayload{ID: "q2"},
	})
	if len(s.Queue) != 2 || s.Queue[1].ID != "q3" {
		t.Fatalf("cancel by id: %+v", s.Queue)
	}

	apply(s, sessionstore.Event{Type: sessionstore.EventMessageCancelled, CorrelationID: "c3"})
	if len(s.Queue) != 1 || s.Queue[0].ID != "q1" {
		t.Fatalf("cancel by correlation: %+v", s.Queue)
	}
	if s.Queue[0].Position != 1 {
		t.Errorf("position after cancels = %d, want 1", s.Queue[0].Position)
	}
}

func TestQueue_ClearDropsWaitingRows(t *testing.T) {
	s := sessionstore.NewSessionState("s1")
	apply(s, queued("q1", "c1", "un"), queued("q2", "c2", "deux"), queued("q3", "c3", "trois"))
	apply(s, sessionstore.Event{Type: sessionstore.EventMessageStarted, CorrelationID: "c1"})
	if len(s.Queue) != 2 {
		t.Fatalf("before clear: %+v, want c2 and c3 waiting", s.Queue)
	}

	apply(s, sessionstore.Event{Type: sessionstore.EventQueueCleared})

	if len(s.Queue) != 0 {
		t.Fatalf("after clear: %+v, want empty (all were waiting)", s.Queue)
	}
}

func TestQueue_ReplayIsIdempotent(t *testing.T) {
	s := sessionstore.NewSessionState("s1")
	e := queued("q1", "c1", "un")
	apply(s, e, e, e)

	if len(s.Queue) != 1 {
		t.Fatalf("replay duplicated the row: %+v", s.Queue)
	}
}

func TestQueue_ColdRebuildMatchesLiveState(t *testing.T) {
	events := []sessionstore.Event{
		queued("q1", "c1", "un"),
		queued("q2", "c2", "deux"),
		{Type: sessionstore.EventMessageStarted, CorrelationID: "c1"},
		queued("q3", "c3", "trois"),
		{Type: sessionstore.EventMessageDone, CorrelationID: "c1"},
	}

	live := sessionstore.NewSessionState("s1")
	apply(live, events...)

	cold := sessionstore.NewSessionState("s1")
	apply(cold, events...)

	if len(cold.Queue) != len(live.Queue) {
		t.Fatalf("cold len %d != live len %d", len(cold.Queue), len(live.Queue))
	}
	for i := range live.Queue {
		if !reflect.DeepEqual(cold.Queue[i], live.Queue[i]) {
			t.Errorf("row %d differs:\n cold %+v\n live %+v", i, cold.Queue[i], live.Queue[i])
		}
	}
	if len(live.Queue) != 2 || live.Queue[0].Position != 1 || live.Queue[1].Position != 2 {
		t.Errorf("unexpected final queue: %+v", live.Queue)
	}
}

func TestQueue_IgnoresMalformedEvents(t *testing.T) {
	s := sessionstore.NewSessionState("s1")
	apply(s,
		sessionstore.Event{Type: sessionstore.EventMessageQueued},
		sessionstore.Event{Type: sessionstore.EventMessageQueued, Queue: &sessionstore.QueuePayload{}},
		sessionstore.Event{Type: sessionstore.EventMessageCancelled},
	)
	if len(s.Queue) != 0 {
		t.Fatalf("malformed events created rows: %+v", s.Queue)
	}
}

func TestQueue_AttachmentCountProjected(t *testing.T) {
	s := sessionstore.NewSessionState("s1")
	apply(s, sessionstore.Event{
		Type:  sessionstore.EventMessageQueued,
		Queue: &sessionstore.QueuePayload{ID: "q1", CorrelationID: "c1", Message: "", AttachmentCount: 3},
	})
	if len(s.Queue) != 1 || s.Queue[0].AttachmentCount != 3 {
		t.Fatalf("attachment count not projected: %+v", s.Queue)
	}
}
