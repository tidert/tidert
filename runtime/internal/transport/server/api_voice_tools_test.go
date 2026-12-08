package server

import (
	"context"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/application/voice"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

func TestCallTools_KeepOnlyWhatMakesSenseOnACall(t *testing.T) {
	in := []llm.ToolSpec{{Name: "knowledge.search"}, {Name: "context_builder.reply"}, {Name: "context_builder__attach_file"}, {Name: "calendar__book"}}
	out := (&Daemon{}).callTools(context.Background(), "u", "a", in, nil)
	if len(out) != 1 || out[0].Name != "calendar__book" {
		t.Fatalf("want only the business tool when no knowledge base is attached, got %+v", out)
	}
}

func TestCallHistory_ResumesTheConversationWithoutTheNewOpening(t *testing.T) {
	msgs := []sessionstore.Message{
		{Role: "assistant", Content: "Bonjour !"},
		{Role: "user", Content: "Trente croissants pour samedi"},
		{Role: "tool", Content: "{}"},
		{Role: "assistant", Content: "C'est noté."},
		{Role: "assistant", Content: "Bonjour !"},
	}
	got := callHistory(msgs, "Bonjour !", 40)
	if len(got) != 3 || got[1].Text != "Trente croissants pour samedi" || got[2].Text != "C'est noté." {
		t.Fatalf("want the previous exchanges without the opening just spoken, got %+v", got)
	}
	if last := callHistory(msgs, "Bonjour !", 2); len(last) != 2 || last[0].Role != "user" {
		t.Fatalf("the limit keeps the most recent messages, got %+v", last)
	}
	if callHistory(msgs, "", 0) != nil {
		t.Fatal("0 turns off the history")
	}
}

func TestHistoryTranscript_ReadsLikeTheConversationSoFar(t *testing.T) {
	got := historyTranscript([]voice.Turn{{Role: "user", Text: "Trente croissants"}, {Role: "assistant", Text: "C'est noté."}})
	if got != "Caller: Trente croissants\nYou: C'est noté." {
		t.Fatalf("transcript = %q", got)
	}
}

func TestCallTools_OnlyTheToolsDeclaredForTheAgent(t *testing.T) {
	in := []llm.ToolSpec{{Name: "memory__remember"}, {Name: "memory__task_create"}, {Name: "memory__set_goal"}, {Name: "filesystem__write"}, {Name: "context_builder__background_run"}, {Name: "connector__gmail_send"}}
	declared := map[string][]string{"memory": {"remember"}, "filesystem": {"write"}, "connector": {"*"}}
	out := (&Daemon{}).callTools(context.Background(), "u", "a", in, declared)
	var names []string
	for _, t := range out {
		names = append(names, t.Name)
	}
	if strings.Join(names, ",") != "memory__remember,filesystem__write,connector__gmail_send" {
		t.Fatalf("tools on the call = %v", names)
	}
}
