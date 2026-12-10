package server

import (
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

func TestUserLocale_TheOwnersLanguageOutlivesARestart(t *testing.T) {
	d := sarahHarness(t).daemon
	if err := d.gdb.AutoMigrate(&models.UserPreference{}); err != nil {
		t.Fatal(err)
	}
	prevOn, prevLookup := onUserLocale, lookupUserLocale
	onUserLocale, lookupUserLocale = d.rememberUserLocale, d.storedUserLocale
	defer func() { onUserLocale, lookupUserLocale = prevOn, prevLookup }()

	d.rememberUserLocale("owner-fr", "fr")
	userLocales.Delete("owner-fr")
	if got := UserLocale("owner-fr"); got != "fr" {
		t.Fatalf("after a restart the owner's language is %q, want fr", got)
	}
	d.rememberUserLocale("owner-fr", "en")
	userLocales.Delete("owner-fr")
	if got := UserLocale("owner-fr"); got != "en" {
		t.Fatalf("a new language is %q, want en", got)
	}
	if got := UserLocale("nobody"); got != "" {
		t.Fatalf("an unknown owner has %q", got)
	}
}
