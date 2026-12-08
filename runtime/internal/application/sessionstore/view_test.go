package sessionstore

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestEnvelope_ShapeHasAllLegacyFields(t *testing.T) {
	ev := Event{
		Seq:        42,
		Type:       EventAssistantMessage,
		TsUnixNano: time.Date(2026, 5, 27, 12, 30, 0, 123_000_000, time.UTC).UnixNano(),
		SessionID:  "sess-abc",
		AppID:      "app-x",
		UserID:     "user-1",
		Message:    &MessagePayload{Role: "assistant", Content: "hello"},
	}
	builder := NewEnvelopeBuilder("inst-test-1", []string{"chat", "tools"})
	env := builder.Build(&ev)

	data, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)

	required := []string{
		`"event_id":"sess-abc:42"`,
		`"type":"assistant_message"`,
		`"kind":"session"`,
		`"seq":42`,
		`"app_id":"app-x"`,
		`"session_id":"sess-abc"`,
		`"ts":"2026-05-27T12:30:00.123Z"`,
		`"control":false`,
		`"capabilities":["chat","tools"]`,
		`"user_id":"user-1"`,
		`"instance_id":"inst-test-1"`,
		`"payload":`,
	}
	for _, key := range required {
		if !strings.Contains(got, key) {
			t.Errorf("envelope JSON missing %q\nfull: %s", key, got)
		}
	}
	if strings.Contains(got, "_dropped_pre_bootstrap") {
		t.Errorf("envelope must omit _dropped_pre_bootstrap when false; got: %s", got)
	}
}

func TestEnvelope_CarriesCorrelationID(t *testing.T) {
	prog := Event{
		Seq: 7, Type: EventToolProgress, SessionID: "s", TsUnixNano: time.Now().UnixNano(),
		CorrelationID: "parent-call",
		Tool:          &ToolPayload{CallID: "parent-call:0", Name: "filesystem.read", Status: "completed"},
	}
	got := string(mustJSON(t, NewEnvelopeBuilder("i", nil).Build(&prog)))
	if !strings.Contains(got, `"correlation_id":"parent-call"`) {
		t.Errorf("tool_progress envelope missing correlation_id on the wire\nfull: %s", got)
	}

	plain := Event{Seq: 1, Type: EventAssistantMessage, SessionID: "s", TsUnixNano: time.Now().UnixNano(),
		Message: &MessagePayload{Role: "assistant", Content: "hi"}}
	if strings.Contains(string(mustJSON(t, NewEnvelopeBuilder("i", nil).Build(&plain))), "correlation_id") {
		t.Errorf("plain event must omit correlation_id")
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestEnvelope_ControlEventsMarkedControl(t *testing.T) {
	controlTypes := []EventType{
		EventSessionStarted, EventSessionEnded, EventSessionInterrupt,
		EventCompactDone, EventQuarantine,
	}
	for _, typ := range controlTypes {
		ev := Event{Seq: 1, Type: typ, SessionID: "s", TsUnixNano: time.Now().UnixNano()}
		env := BuildEnvelope(&ev)
		if !env.Control {
			t.Errorf("%s: control should be true", typ)
		}
	}
}

func TestEnvelope_ErrorEventGetsErrorKind(t *testing.T) {
	ev := Event{
		Seq:        1,
		Type:       EventError,
		SessionID:  "s",
		TsUnixNano: time.Now().UnixNano(),
		Error:      &ErrorPayload{Code: "X", Message: "broken"},
	}
	env := BuildEnvelope(&ev)
	if env.Kind != "error" {
		t.Errorf("error event kind = %q, want error", env.Kind)
	}
}

func TestEnvelope_SessionEventsGetSessionKind(t *testing.T) {
	sessionTypes := []EventType{
		EventUserMessage, EventAssistantMessage,
		EventToolCall, EventToolResult,
		EventMemoryRemember, EventWorkspaceWrite,
		EventApprovalRequest, EventWidget,
	}
	for _, typ := range sessionTypes {
		ev := Event{Seq: 1, Type: typ, SessionID: "s", TsUnixNano: time.Now().UnixNano()}
		env := BuildEnvelope(&ev)
		if env.Kind != "session" {
			t.Errorf("%s: kind = %q, want session", typ, env.Kind)
		}
	}
}

func TestEnvelope_TsIsISO8601(t *testing.T) {
	ev := Event{
		Seq:        1,
		Type:       EventUserMessage,
		TsUnixNano: time.Date(2026, 1, 15, 9, 0, 0, 0, time.UTC).UnixNano(),
		SessionID:  "s",
	}
	env := BuildEnvelope(&ev)
	if env.Ts != "2026-01-15T09:00:00Z" {
		t.Errorf("ts = %q, want 2026-01-15T09:00:00Z", env.Ts)
	}
	if _, err := time.Parse(time.RFC3339Nano, env.Ts); err != nil {
		t.Errorf("ts not parseable as RFC3339Nano: %v", err)
	}
}

func TestPrimaryRoomFor_PrefersSessionStrictIsolation(t *testing.T) {
	cases := []struct {
		name string
		ev   Event
		want string
	}{
		{"session+app+user", Event{SessionID: "s", AppID: "a", UserID: "u"}, "session:s"},
		{"app+user only", Event{AppID: "a", UserID: "u"}, "app:a"},
		{"user only", Event{UserID: "u"}, "user:u"},
		{"empty", Event{}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := PrimaryRoomFor(&tc.ev)
			if got != tc.want {
				t.Errorf("PrimaryRoomFor(%+v) = %q, want %q", tc.ev, got, tc.want)
			}
		})
	}
}

func TestHistoryMessage_TsIsISO8601(t *testing.T) {
	tsNano := time.Date(2026, 3, 10, 14, 22, 33, 456_000_000, time.UTC).UnixNano()
	state := NewSessionState("s")
	state.Messages = []Message{
		{Seq: 1, Role: "user", Content: "hi", TsUnixNano: tsNano},
	}
	resp := BuildHistory(state, state.Messages, nil, ViewOptions{InstanceID: "inst-test"})
	if len(resp.Messages) != 1 {
		t.Fatalf("messages: %d", len(resp.Messages))
	}
	if resp.Messages[0].Ts != "2026-03-10T14:22:33.456Z" {
		t.Errorf("message ts = %q", resp.Messages[0].Ts)
	}
}

// Regression coverage for the query-param mismatch that made getHistory
// (api_sessions.go) always ignore the client's cursor - it read "since" /
// "limit" while the web client has only ever sent since_seq / before_seq /
// events_limit, so every request fell through to "return literally
// everything". _backfillSince (chat.old.ts) then replayed the ENTIRE
// session on every reconnect via its dedup-bypassing fromReplay path,
// producing duplicate assistant bubbles. Pins BuildHistory's two
// pagination directions directly so a future param/plumbing regression
// fails here instead of only being visible as "messages duplicate on
// reconnect" in the running app.
func seqEvents(seqs ...uint64) []Event {
	out := make([]Event, len(seqs))
	for i, s := range seqs {
		out[i] = Event{Seq: s, Type: EventUserMessage, SessionID: "s", TsUnixNano: int64(s)}
	}
	return out
}

func eventSeqs(t *testing.T, resp *HistoryResponse) []uint64 {
	t.Helper()
	got := make([]uint64, len(resp.Events))
	for i, e := range resp.Events {
		got[i] = e.Seq
	}
	return got
}

func TestBuildHistory_ForwardPagination_SinceSeq(t *testing.T) {
	state := NewSessionState("s")
	events := seqEvents(1, 2, 3, 4, 5)

	// since_seq=2, limit=2 → the two events right after the cursor, oldest
	// first - what _backfillSince needs to catch up on exactly what it missed.
	resp := BuildHistory(state, nil, events, ViewOptions{StartSeq: 2, MaxEvents: 2, InstanceID: "i"})
	if got := eventSeqs(t, resp); len(got) != 2 || got[0] != 3 || got[1] != 4 {
		t.Fatalf("forward page = %v, want [3 4]", got)
	}
	if !resp.EventsHasMore {
		t.Error("EventsHasMore should be true - seq 5 remains")
	}
	if resp.EventsNextSeq != 5 {
		t.Errorf("EventsNextSeq = %d, want 5", resp.EventsNextSeq)
	}

	// since_seq=0 (no cursor) with no limit must return everything - the
	// exact bug scenario: unbounded, from the start, is only correct when
	// the client actually asked for that.
	full := BuildHistory(state, nil, events, ViewOptions{StartSeq: 0, InstanceID: "i"})
	if got := eventSeqs(t, full); len(got) != 5 {
		t.Fatalf("unbounded forward page = %v, want all 5", got)
	}
	if full.EventsHasMore {
		t.Error("EventsHasMore should be false - nothing left")
	}
}

func TestBuildHistory_BackwardPagination_BeforeSeq(t *testing.T) {
	state := NewSessionState("s")
	events := seqEvents(1, 2, 3, 4, 5)

	// before_seq=0 (the "from the end" sentinel) + limit=2 → the LAST two
	// events, not the first two. This is what _loadHistory's initial
	// before_seq=0&events_limit=2000 call means - forward StartSeq math
	// cannot produce this (it always anchors at the start of the range).
	resp := BuildHistory(state, nil, events, ViewOptions{Backward: true, BeforeSeq: 0, MaxEvents: 2, InstanceID: "i"})
	if got := eventSeqs(t, resp); len(got) != 2 || got[0] != 4 || got[1] != 5 {
		t.Fatalf("backward page (from end) = %v, want [4 5]", got)
	}
	if !resp.EventsHasMoreBack {
		t.Error("EventsHasMoreBack should be true - seq 1,2,3 remain")
	}
	if resp.EventsPrevSeq != 4 {
		t.Errorf("EventsPrevSeq = %d, want 4 (so the next before_seq call excludes this page)", resp.EventsPrevSeq)
	}

	// Scroll-up: before_seq=4 (the cursor loadMoreHistory received above)
	// + limit=2 → the page strictly before it.
	older := BuildHistory(state, nil, events, ViewOptions{Backward: true, BeforeSeq: resp.EventsPrevSeq, MaxEvents: 2, InstanceID: "i"})
	if got := eventSeqs(t, older); len(got) != 2 || got[0] != 2 || got[1] != 3 {
		t.Fatalf("backward page (before 4) = %v, want [2 3]", got)
	}
	if !older.EventsHasMoreBack {
		t.Error("EventsHasMoreBack should be true - seq 1 remains")
	}

	// Walking all the way back must terminate with EventsHasMoreBack=false,
	// never re-serving an already-seen page (the exact duplicate-message
	// failure mode when this cursor math is broken).
	oldest := BuildHistory(state, nil, events, ViewOptions{Backward: true, BeforeSeq: older.EventsPrevSeq, MaxEvents: 2, InstanceID: "i"})
	if got := eventSeqs(t, oldest); len(got) != 1 || got[0] != 1 {
		t.Fatalf("backward page (before 2) = %v, want [1]", got)
	}
	if oldest.EventsHasMoreBack {
		t.Error("EventsHasMoreBack should be false - seq 1 is the oldest event")
	}
}

// Regression coverage: the initial "from the end" page must never start
// mid-turn, or the client loses that turn's own user_message and the start
// of its response (see chat.old.ts's per-step hasText/thinking guards -
// those recover WITHIN a page, but only this can recover content BEFORE it).
func TestBuildHistory_BackwardPagination_InitialLoadDoesNotSplitTurn(t *testing.T) {
	state := NewSessionState("s")
	events := []Event{
		{Seq: 1, Type: EventUserMessage, SessionID: "s", CorrelationID: "A"},
		{Seq: 2, Type: EventAssistantMessage, SessionID: "s", CorrelationID: "A"},
		{Seq: 3, Type: EventTurnEnded, SessionID: "s", CorrelationID: "A"},
		{Seq: 4, Type: EventUserMessage, SessionID: "s", CorrelationID: "B"},
		{Seq: 5, Type: EventAssistantMessage, SessionID: "s", CorrelationID: "B"},
		{Seq: 6, Type: EventAssistantMessage, SessionID: "s", CorrelationID: "B"},
		{Seq: 7, Type: EventAssistantMessage, SessionID: "s", CorrelationID: "B"},
		{Seq: 8, Type: EventAssistantMessage, SessionID: "s", CorrelationID: "B"},
		{Seq: 9, Type: EventAssistantMessage, SessionID: "s", CorrelationID: "B"},
		{Seq: 10, Type: EventTurnEnded, SessionID: "s", CorrelationID: "B"},
	}

	// MaxEvents=3 would naively return [8,9,10] - all inside turn B, but B
	// actually starts at seq 4. The page must extend back to include it whole.
	resp := BuildHistory(state, nil, events, ViewOptions{Backward: true, BeforeSeq: 0, MaxEvents: 3, InstanceID: "i"})
	got := eventSeqs(t, resp)
	if len(got) != 7 || got[0] != 4 || got[len(got)-1] != 10 {
		t.Fatalf("initial page = %v, want [4..10] (all of turn B, not split)", got)
	}
	if resp.EventsPrevSeq != 4 {
		t.Errorf("EventsPrevSeq = %d, want 4", resp.EventsPrevSeq)
	}
	if !resp.EventsHasMoreBack {
		t.Error("EventsHasMoreBack should be true - turn A (seq 1-3) remains")
	}

	// A scroll-up page (BeforeSeq > 0) keeps the fixed budget - extending
	// every page would defeat pagination once the user is scrolling history
	// they've already chosen to page through.
	older := BuildHistory(state, nil, events, ViewOptions{Backward: true, BeforeSeq: resp.EventsPrevSeq, MaxEvents: 2, InstanceID: "i"})
	if got := eventSeqs(t, older); len(got) != 2 || got[0] != 2 || got[1] != 3 {
		t.Fatalf("scroll-up page = %v, want [2 3] (fixed budget, no extension)", got)
	}
}

// Regression coverage for SnapshotCutoff being hardcoded to 0 (so the
// client's `truncated` gap-detection - chat.old.ts's _backfillSince - never
// fired even when the requested watermark predated a real compaction cutoff)
// and for the entirely absent `truncated` field.
func TestBuildHistory_Truncated_WhenWatermarkPredatesCutoff(t *testing.T) {
	state := NewSessionState("s")
	events := seqEvents(10, 11, 12)

	// since_seq=5, cutoff=8: the client thinks it's caught up to 5, but
	// events 6,7 were pruned at compaction (cutoff=8) - genuinely unfillable.
	resp := BuildHistory(state, nil, events, ViewOptions{StartSeq: 5, SnapshotCutoff: 8, InstanceID: "i"})
	if !resp.Truncated {
		t.Error("Truncated should be true - watermark 5 predates cutoff 8")
	}
	if resp.SnapshotCutoff != 8 {
		t.Errorf("SnapshotCutoff = %d, want 8 (was hardcoded to 0 before this fix)", resp.SnapshotCutoff)
	}

	// since_seq=8 (== cutoff): nothing was pruned past the client's watermark.
	caughtUp := BuildHistory(state, nil, events, ViewOptions{StartSeq: 8, SnapshotCutoff: 8, InstanceID: "i"})
	if caughtUp.Truncated {
		t.Error("Truncated should be false - watermark 8 does not predate cutoff 8")
	}

	// No compaction ever happened (SnapshotCutoff=0): never truncated,
	// regardless of watermark.
	never := BuildHistory(state, nil, events, ViewOptions{StartSeq: 0, SnapshotCutoff: 0, InstanceID: "i"})
	if never.Truncated {
		t.Error("Truncated should be false when the session was never compacted")
	}

	// Backward (before_seq) requests have no "gap since last visit" to
	// violate - Truncated must stay false even with a watermark-like value
	// that would trip the forward check.
	backward := BuildHistory(state, nil, events, ViewOptions{Backward: true, BeforeSeq: 11, SnapshotCutoff: 8, InstanceID: "i"})
	if backward.Truncated {
		t.Error("Truncated must be false for backward (before_seq) requests")
	}
}

func TestHistoryResponse_TurnActiveAndPendingQueuePresent(t *testing.T) {
	state := NewSessionState("s")
	resp := BuildHistory(state, nil, nil, ViewOptions{InstanceID: "inst"})
	data, _ := json.Marshal(resp)
	got := string(data)
	if !strings.Contains(got, `"turn_active":`) {
		t.Errorf("missing turn_active in response: %s", got)
	}
	if !strings.Contains(got, `"pending_queue":[]`) {
		t.Errorf("pending_queue must be empty array, got: %s", got)
	}
	if !strings.Contains(got, `"instance_id":"inst"`) {
		t.Errorf("missing instance_id: %s", got)
	}
}
