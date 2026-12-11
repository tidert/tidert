package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"

	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

func TestCallerKeys_OnlyWhenTheCallerIsKnown(t *testing.T) {
	if got := phoneCallerKey(" +33 6 12-34-56-78 "); got != "tel:+33612345678" {
		t.Fatalf("phone key = %q", got)
	}
	if phoneCallerKey("") != "" || phoneCallerKey("anonymous") != "" {
		t.Fatal("no number means no key: the caller is not recognized")
	}
	if userCallerKey("u1") != "user:u1" || userCallerKey("") != "" || userCallerKey("anonymous") != "" {
		t.Fatal("browser calls are keyed by the signed-in user only")
	}
}

func TestRecallContext_TellsTheAgentWhoIsCalling(t *testing.T) {
	if recallContext(nil) != "" {
		t.Fatal("a first-time caller gets no recall")
	}
	start := time.Date(2026, 9, 12, 10, 0, 0, 0, time.Local)
	end := start.Add(90 * time.Second)
	got := recallContext([]models.VoiceCall{{StartedAt: start, EndedAt: &end, Transcript: "Appelant : Durand, 30 croissants pour samedi"}})
	for _, want := range []string{"called 1 time(s) before", "2026-09-12 10:00 (1m30s)", "30 croissants"} {
		if !strings.Contains(got, want) {
			t.Fatalf("recall misses %q:\n%s", want, got)
		}
	}
	long := strings.Repeat("x", recallChars*2)
	if got := recallContext([]models.VoiceCall{{StartedAt: start, Transcript: long}, {StartedAt: start, Transcript: long}}); len(got) > recallChars+1000 {
		t.Fatalf("recall exceeds its budget: %d chars", len(got))
	}
}

func TestTransferActions_OnlyOnARealPhoneCall(t *testing.T) {
	if got := (&Daemon{}).transferActions(context.Background(), "s1", map[string]string{"Accueil": "+33612345678"}, ""); got != nil {
		t.Fatalf("a call without a carrier call cannot be transferred, got %d actions", len(got))
	}
}

func TestAnnouncedOpening_TellsTheCallerItIsAnAssistant(t *testing.T) {
	s := voiceSettings{Opening: "Boulangerie Martin, bonjour !", Disclosure: "Vous parlez avec un assistant virtuel.", Recording: "Cet appel est enregistré."}
	if got := announcedOpening(s, &schema.VoiceBlock{}); got != "Boulangerie Martin, bonjour ! Vous parlez avec un assistant virtuel." {
		t.Fatalf("by default the assistant is announced, got %q", got)
	}
	off := false
	if got := announcedOpening(s, &schema.VoiceBlock{DiscloseAI: &off, RecordAudio: true}); got != "Boulangerie Martin, bonjour ! Cet appel est enregistré." {
		t.Fatalf("a recorded call is always announced, got %q", got)
	}
}
