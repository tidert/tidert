package sessionstore

import "testing"

func sysMsg(source string) Event {
	extra := map[string]any{}
	if source != "" {
		extra["source"] = source
	}
	return Event{Type: EventSystemMessage, SessionID: "s1", Message: &MessagePayload{
		Role: "system", Content: "<tide-directive>steer the model</tide-directive>",
		Parts: []MessagePart{{Type: PartTypeText, Text: "steer"}}, Extra: extra,
	}}
}

// Every system message source the runtime emits today, plus one it may add
// tomorrow and one with no source at all: none reaches a client.
func TestClientView_EverySteeringSourceIsWithheld(t *testing.T) {
	for _, src := range []string{
		"hook_inject_message", "background_notification", "cron_reminder", "compaction_summary",
		"behavior_enforcement", "behavior_classifier", "skill_use", "template", "other",
		"mid_turn_inject", "approval_resume", "question_resume", "fork_seed",
		"", "a_directive_added_next_year",
	} {
		if _, ok := sysMsg(src).ClientView(); ok {
			t.Fatalf("system message %q reached the client", src)
		}
	}
}

func TestClientView_PeopleFacingSystemMessagesPass(t *testing.T) {
	if v, ok := sysMsg("channel_membership").ClientView(); !ok || v.Message.Content == "" {
		t.Fatal("a channel membership line must reach the client intact")
	}
	ev := sysMsg("mode_switch")
	ev.Message.Extra["mode_id"] = "plan"
	v, ok := ev.ClientView()
	if !ok || v.Message.Extra["mode_id"] != "plan" {
		t.Fatal("a mode switch must reach the client with its mode_id")
	}
	if v.Message.Content != "Mode: plan" || len(v.Message.Parts) != 0 {
		t.Fatalf("a mode switch reaches the client as a neutral line, never the directive: %q", v.Message.Content)
	}
	if ev.Message.Content == "" {
		t.Fatal("ClientView must not modify the journal's own event")
	}
}

func TestClientView_OtherEventsUntouched(t *testing.T) {
	ev := Event{Type: EventAssistantMessage, Message: &MessagePayload{Role: "assistant", Content: "Bonjour"}}
	if v, ok := ev.ClientView(); !ok || v.Message != ev.Message {
		t.Fatal("a chat message must pass as is, without a copy")
	}
	if _, ok := (Event{Type: EventMessageTokens}).ClientView(); ok {
		t.Fatal("message_tokens stays internal")
	}
}

func TestClientMessages_DropsSystemRows(t *testing.T) {
	in := []Message{{Role: "user", Content: "a"}, {Role: "system", Content: "directive"}, {Role: "assistant", Content: "b"}}
	out := ClientMessages(in)
	if len(out) != 2 || out[0].Role != "user" || out[1].Role != "assistant" {
		t.Fatalf("got %+v", out)
	}
	clean := []Message{{Role: "user"}, {Role: "assistant"}}
	if got := ClientMessages(clean); &got[0] != &clean[0] {
		t.Fatal("a transcript with no system row must be returned without a copy")
	}
}

func BenchmarkClientView(b *testing.B) {
	chat := Event{Type: EventAssistantMessage, Message: &MessagePayload{Role: "assistant", Content: "x"}}
	steer := sysMsg("compaction_summary")
	for i := 0; i < b.N; i++ {
		_, _ = chat.ClientView()
		_, _ = steer.ClientView()
	}
}

func TestClientViewHidesServerPaths(t *testing.T) {
	e := Event{Type: EventSessionStarted, Meta: &MetaPayload{Title: "t", Workdir: "/srv/workdirs/u/s"}}
	v, ok := e.ClientView()
	if !ok || v.Meta.Workdir != "" || v.Meta.Title != "t" || e.Meta.Workdir == "" {
		t.Fatalf("client copy drops the workdir, the journal keeps it: %+v / %+v", v.Meta, e.Meta)
	}
}

func TestClientBoundary_StripsEmbeddedRuntimeDirectivesFromAssistantMessages(t *testing.T) {
	raw := "Disposition finale verifiee. Je consigne la decouverte de format\n\n" +
		"<tide-directive type=\"interrupted\" severity=\"info\">\n" +
		"<task>Response interrupted before completion - generation was stopped here on request.</task>\n" +
		"</tide-directive>"

	ev := Event{
		Type: EventAssistantMessage,
		Message: &MessagePayload{
			Role:    "assistant",
			Content: raw,
			Parts:   []MessagePart{{Type: PartTypeText, Text: raw}},
		},
	}
	view, ok := ev.ClientView()
	if !ok {
		t.Fatal("expected partial assistant text before directive to remain visible")
	}
	want := "Disposition finale verifiee. Je consigne la decouverte de format"
	if view.Message.Content != want || len(view.Message.Parts) != 1 || view.Message.Parts[0].Text != want {
		t.Fatalf("ClientView leaked directive: content=%q parts=%+v", view.Message.Content, view.Message.Parts)
	}
	// Stored event must remain intact.
	if ev.Message.Content != raw {
		t.Fatal("ClientView mutated stored event")
	}

	// Directive-only assistant event must be completely withheld.
	onlyDir := Event{
		Type: EventAssistantMessage,
		Message: &MessagePayload{
			Role:    "assistant",
			Content: "<tide-directive type=\"stop\" severity=\"critical\"><task>continue</task></tide-directive>",
		},
	}
	if _, ok := onlyDir.ClientView(); ok {
		t.Fatal("directive-only assistant event must not reach client")
	}

	// ClientMessages transcript sanitizer must also strip directives from persisted history.
	msgs := ClientMessages([]Message{
		{Role: "assistant", Content: raw, Parts: []MessagePart{{Type: PartTypeText, Text: raw}}},
		{Role: "assistant", Content: "<tide-directive type=\"stop\"><task>hidden</task></tide-directive>"},
	})
	if len(msgs) != 1 || msgs[0].Content != want || msgs[0].Parts[0].Text != want {
		t.Fatalf("ClientMessages leaked directive: %+v", msgs)
	}
}

