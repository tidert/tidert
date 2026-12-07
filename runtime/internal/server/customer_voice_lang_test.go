package server

import (
	"context"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/identity"
	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
)

func TestVoiceNote_TheCompanysCountryImposesTheLanguage(t *testing.T) {
	t.Setenv("FLUXRT_DEFAULT_COUNTRY", "")
	t.Setenv("FLUXRT_PAY_DEFAULT_COUNTRY", "")
	h := voiceHarness(t)
	d := h.daemon
	ctx := context.Background()
	if err := d.gdb.AutoMigrate(&models.CompanyProfile{}); err != nil {
		t.Fatal(err)
	}
	company := func(owner, country, locale string) {
		d.gdb.Create(&models.CompanyProfile{OwnerScope: identity.UserScope(owner), Answers: `{"country":{"label":"Country","value":"` + country + `"}}`, UpdatedAt: time.Now()})
		if locale != "" {
			userLocales.Store(owner, locale)
			t.Cleanup(func() { userLocales.Delete(owner) })
		}
	}
	company("ivoire", "CI", "en")
	company("lagos", "NG", "fr")
	company("rio", "BR", "")
	company("nowhere", "", "es-MX")
	for owner, want := range map[string]string{"ivoire": "fr", "lagos": "en", "rio": "pt", "nowhere": "es", "unknown": "fr"} {
		if got := d.voiceNoteLanguage(ctx, owner); got != want {
			t.Fatalf("%s: the voice note is transcribed in %q, got %q", owner, want, got)
		}
	}
}
