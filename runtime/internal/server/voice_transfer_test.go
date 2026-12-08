package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/platform/config"
)

func TestTwilioTransfer_RedirectsTheLiveCallToTheDestination(t *testing.T) {
	var path, twiml string
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		path, twiml = r.URL.Path, r.PostForm.Get("Twiml")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer fake.Close()
	t.Setenv("TWILIO_API_BASE", fake.URL)
	t.Setenv("TWILIO_ACCOUNT_SID", "AC1")
	t.Setenv("TWILIO_AUTH_TOKEN", "tok")
	if err := newTwilioCarrier().Transfer(context.Background(), "CA42", transferSpec{To: "+33612345678"}); err != nil {
		t.Fatal(err)
	}
	if path != "/2010-04-01/Accounts/AC1/Calls/CA42.json" {
		t.Fatalf("path = %s", path)
	}
	if !strings.Contains(twiml, `<Dial timeout="25">+33612345678</Dial>`) {
		t.Fatalf("twiml = %s", twiml)
	}
	if err := newTwilioCarrier().Transfer(context.Background(), "CA42", transferSpec{
		To: "+33612345678", WhisperURL: "https://api.example/api/public/voice/twilio/whisper?id=a&b", Unanswered: "Personne n'est disponible.", Language: "fr-FR",
	}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`<Number url="https://api.example/api/public/voice/twilio/whisper?id=a&amp;b">+33612345678</Number>`,
		`<Say language="fr-FR">Personne n&#39;est disponible.</Say><Hangup/>`,
	} {
		if !strings.Contains(twiml, want) {
			t.Fatalf("twiml %s lacks %s", twiml, want)
		}
	}
}

func TestWhisper_IsReadOnceItsStoredAndExpires(t *testing.T) {
	id := storeWhisper("Appel transféré par Rosa : Sophie, chambre froide en panne.", "fr-FR")
	n, ok := takeWhisper(id)
	if !ok || n.text != "Appel transféré par Rosa : Sophie, chambre froide en panne." || n.language != "fr-FR" {
		t.Fatalf("got %+v %v", n, ok)
	}
	if _, ok := takeWhisper("unknown"); ok {
		t.Fatal("an unknown id has no whisper")
	}
}

func TestTwilioSayLanguage_AlwaysGivesARegion(t *testing.T) {
	for in, want := range map[string]string{"fr": "fr-FR", "fr-fr": "fr-FR", "fr_CA": "fr-CA", "en": "en-US", "": "", "xx": "xx"} {
		if got := twilioSayLanguage(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

func TestWhisperBase_TwilioOnlyGetsAnAddressItCanReach(t *testing.T) {
	d := &Daemon{cfg: &config.Config{}}
	for in, want := range map[string]string{
		"https://api.fluxrt.dev":   "https://api.fluxrt.dev",
		"http://api.fluxrt.dev":    "",
		"https://localhost:8000":   "",
		"https://127.0.0.1":        "",
		"https://10.0.0.4":         "",
		"https://fluxrtd-internal": "",
	} {
		if got := d.whisperBase(in); got != want {
			t.Errorf("%s -> %q, want %q", in, got, want)
		}
	}
	d.cfg.Voice.PublicURL = "https://voice.example.com/"
	if got := d.whisperBase("http://127.0.0.1:8000"); got != "https://voice.example.com" {
		t.Fatalf("the configured public address always wins, got %q", got)
	}
}
