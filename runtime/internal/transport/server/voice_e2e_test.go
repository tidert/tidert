package server

import (
	"context"
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/brand"
)

func TestVoiceE2E_ACallIsAnsweredTransferredWithContextAndReported(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	ctx := context.Background()
	h.mux.Post("/api/public/voice/{carrier}/whisper", d.voiceWhisper)

	twilioCalls := make(chan string, 4)
	twilio := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if strings.HasSuffix(r.URL.Path, "/Calls/CA9.json") {
			twilioCalls <- r.PostForm.Get("Twiml")
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer twilio.Close()
	t.Setenv("TWILIO_API_BASE", twilio.URL)
	t.Setenv("TWILIO_ACCOUNT_SID", "AC1")
	t.Setenv("TWILIO_AUTH_TOKEN", "twilio-secret")

	reports := make(chan map[string]any, 4)
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/events/dispatch" && brand.Header(r.Header, "Service-Token") == "events-secret" {
			var body map[string]any
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &body)
			reports <- body
		}
		_, _ = w.Write([]byte(`{"sent":true}`))
	}))
	defer auth.Close()
	t.Setenv("FLUXRT_AUTH_URL", auth.URL)
	t.Setenv("FLUXRT_INTERNAL_EVENTS_SECRET", "events-secret")

	code, out := h.do(t, "POST", "/api/voice/lines", "alice", map[string]any{
		"app_id": "chat", "identity": "sarah", "channel_app": "team-x", "language": "fr",
		"settings": map[string]any{"transfer_to": map[string]string{"Alex": "+33 6 11 22 33 44"}},
	})
	if code != 201 {
		t.Fatalf("create line: %d %v", code, out)
	}
	lineID := out["id"].(string)
	if err := d.gdb.Model(&models.VoiceLine{}).Where("id = ?", lineID).Updates(map[string]any{"number": "+33170000009", "country": "FR"}).Error; err != nil {
		t.Fatal(err)
	}

	form := url.Values{"To": {"+33170000009"}, "From": {"+33712345678"}, "CallSid": {"CA9"}}
	req := httptest.NewRequest("POST", "/api/public/voice/twilio/incoming", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Twilio-Signature", twilioSignature("twilio-secret", "https://daemon.example.com/api/public/voice/twilio/incoming", form))
	rec := httptest.NewRecorder()
	h.mux.ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "<Stream") {
		t.Fatalf("the carrier's webhook opens the stream: %d %s", rec.Code, rec.Body.String())
	}

	code, out = h.do(t, "POST", "/api/voice/lines/"+lineID+"/calls", "voice-service", map[string]any{"from": "+33712345678", "call_sid": "CA9"})
	if code != 201 {
		t.Fatalf("start call: %d %v", code, out)
	}
	sid, callID := out["session_id"].(string), out["call_id"].(string)
	for _, ev := range []sessionstore.Event{
		{Type: sessionstore.EventUserMessage, SessionID: sid, AppID: "chat", UserID: "alice", Message: &sessionstore.MessagePayload{Role: "user", Content: "Bonjour, Sophie Garnier, notre chambre froide est en panne, je voudrais parler à Alex."}},
		{Type: sessionstore.EventAssistantMessage, SessionID: sid, AppID: "chat", UserID: "alice", Message: &sessionstore.MessagePayload{Role: "assistant", Content: "Je vous passe Alex tout de suite."}},
	} {
		if _, err := d.sessionStore.AppendDurable(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}

	actions := d.transferActions(ctx, sid, nil, "https://daemon.example.com")
	if len(actions) != 1 || !strings.Contains(actions[0].Spec.Description, "Available: Alex.") {
		t.Fatalf("the line's own contact is offered: %+v", actions)
	}
	if _, err := actions[0].Check(`{"to":"Alex","summary":"Sophie Garnier, chambre froide en panne, veut une intervention aujourd'hui."}`); err != nil {
		t.Fatal(err)
	}
	actions[0].Run()
	var dial string
	select {
	case dial = <-twilioCalls:
	case <-time.After(5 * time.Second):
		t.Fatal("the transfer never reached the carrier")
	}
	if !strings.Contains(dial, `<Dial timeout="25"><Number url="https://daemon.example.com/api/public/voice/twilio/whisper?id=`) ||
		!strings.Contains(dial, `>+33611223344</Number></Dial>`) ||
		!strings.Contains(dial, `<Say language="fr-FR">La personne demandée n&#39;est pas disponible`) {
		t.Fatalf("the carrier is told to dial Alex with a whisper and a fallback: %s", dial)
	}
	whisperURL := html.UnescapeString(regexp.MustCompile(`<Number url="([^"]+)"`).FindStringSubmatch(dial)[1])
	parsed, _ := url.Parse(whisperURL)
	fetch := func(signed bool) *httptest.ResponseRecorder {
		body := url.Values{"CallSid": {"CA10"}}
		r := httptest.NewRequest("POST", parsed.RequestURI(), strings.NewReader(body.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if signed {
			r.Header.Set("X-Twilio-Signature", twilioSignature("twilio-secret", whisperURL, body))
		}
		w := httptest.NewRecorder()
		h.mux.ServeHTTP(w, r)
		return w
	}
	if w := fetch(false); w.Code != http.StatusForbidden {
		t.Fatalf("an unsigned whisper fetch is refused: %d", w.Code)
	}
	if w := fetch(true); w.Code != 200 || !strings.Contains(w.Body.String(), `<Say language="fr-FR">Appel transféré par Sarah : Sophie Garnier, chambre froide en panne, veut une intervention aujourd&#39;hui.</Say>`) {
		t.Fatalf("Alex hears who is calling and why: %d %s", w.Code, w.Body.String())
	}

	if code, _ := h.do(t, "POST", "/api/voice/calls/"+callID+"/end", "voice-service", map[string]any{}); code != 200 {
		t.Fatalf("end: %d", code)
	}
	var report map[string]any
	select {
	case report = <-reports:
	case <-time.After(5 * time.Second):
		t.Fatal("the owner never got the call report")
	}
	vars, _ := report["variables"].(map[string]any)
	if report["event_key"] != "call.summary" || report["to_user_id"] != "alice" {
		t.Fatalf("report envelope: %v", report)
	}
	for k, want := range map[string]string{
		"agent_name": "Sarah", "agent_handle": "sarah", "line_where": "sur le +33170000009",
		"caller_phone": "+33712345678", "caller_phone_link": "tel:+33712345678", "tag": "autre",
	} {
		if got, _ := vars[k].(string); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	if s, _ := vars["summary"].(string); !strings.Contains(s, "chambre froide") {
		t.Errorf("the summary carries what was said: %q", s)
	}
	var call models.VoiceCall
	d.gdb.First(&call, "id = ?", callID)
	paris, _ := time.LoadLocation("Europe/Paris")
	if got := vars["call_time"]; got != call.StartedAt.In(paris).Format("15:04") {
		t.Errorf("the time is the line's country clock: %v vs %s", got, call.StartedAt.In(paris).Format("15:04"))
	}
	if call.Tag != "autre" || call.Summary == "" {
		t.Errorf("the call keeps its tag and summary: %+v", call)
	}
}
