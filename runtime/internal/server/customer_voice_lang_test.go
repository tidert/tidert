package server

import (
	"context"
	"testing"
)

func TestVoiceNote_TheServersCountryElseTheOwnersLanguageImposesTheLanguage(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	ctx := context.Background()
	userLocales.Store("lagos", "fr")
	userLocales.Store("nowhere", "es-MX")
	t.Cleanup(func() { userLocales.Delete("lagos"); userLocales.Delete("nowhere") })

	t.Setenv("FLUXRT_DEFAULT_COUNTRY", "CI")
	t.Setenv("FLUXRT_PAY_DEFAULT_COUNTRY", "")
	if got := d.voiceNoteLanguage(ctx, "lagos"); got != "fr" {
		t.Fatalf("a server in Côte d'Ivoire transcribes in French whatever the owner's app says, got %q", got)
	}
	t.Setenv("FLUXRT_DEFAULT_COUNTRY", "BR")
	if got := d.voiceNoteLanguage(ctx, "nowhere"); got != "pt" {
		t.Fatalf("a server in Brazil transcribes in Portuguese, got %q", got)
	}
	t.Setenv("FLUXRT_DEFAULT_COUNTRY", "")
	for owner, want := range map[string]string{"nowhere": "es", "unknown": ""} {
		if got := d.voiceNoteLanguage(ctx, owner); got != want {
			t.Fatalf("%s: without a country the owner's language decides, else none: want %q, got %q", owner, want, got)
		}
	}
}
