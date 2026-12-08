package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

func TestVoiceSMS_TheCallReportArrivesBySMSFromTheLineOrTheSenderName(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	ctx := context.Background()
	if err := d.gdb.AutoMigrate(&models.VoiceSMS{}); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var sent []map[string]string
	twilio := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/Messages.json"):
			mu.Lock()
			sent = append(sent, map[string]string{"from": r.PostForm.Get("From"), "to": r.PostForm.Get("To"), "body": r.PostForm.Get("Body")})
			mu.Unlock()
			if r.PostForm.Get("From") == "+33170000009" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"code":21606,"message":"The From phone number is not a valid, SMS-capable number"}`))
				return
			}
			_, _ = w.Write([]byte(`{"sid":"SM1","status":"queued","price":null}`))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/Messages/SM1.json"):
			_, _ = w.Write([]byte(`{"sid":"SM1","status":"delivered","price":"-0.07970","price_unit":"USD"}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer twilio.Close()
	t.Setenv("TWILIO_API_BASE", twilio.URL)
	t.Setenv("TWILIO_ACCOUNT_SID", "AC1")
	t.Setenv("TWILIO_AUTH_TOKEN", "twilio-secret")

	d.cfg.Voice.SMSSender = "Acme"
	h.mux.With(authMiddleware).Patch("/api/voice/lines/{line_id}", d.updateVoiceLine)

	code, out := h.do(t, "POST", "/api/voice/lines", "alice", map[string]any{"app_id": "chat", "identity": "sarah", "language": "fr"})
	if code != 201 {
		t.Fatalf("create line: %d %v", code, out)
	}
	lineID := out["id"].(string)
	if err := d.gdb.Model(&models.VoiceLine{}).Where("id = ?", lineID).Updates(map[string]any{"number": "+33170000009", "country": "FR"}).Error; err != nil {
		t.Fatal(err)
	}

	for body, want := range map[string]string{
		`{"channel":"sms"}`:                           "report.sms_to is needed",
		`{"channel":"sms","sms_to":"06 12 34 56 78"}`: "international format",
		`{"channel":"fax"}`:                           "email, sms, both or none",
	} {
		var report map[string]any
		_ = json.Unmarshal([]byte(body), &report)
		code, out := h.do(t, "PATCH", "/api/voice/lines/"+lineID, "alice", map[string]any{"settings": map[string]any{"report": report}})
		if msg, _ := out["message"].(string); code != 400 || !strings.Contains(msg, want) {
			t.Errorf("%s -> %d %v, want %q", body, code, out, want)
		}
	}
	code, out = h.do(t, "PATCH", "/api/voice/lines/"+lineID, "alice", map[string]any{"settings": map[string]any{"report": map[string]any{"channel": "both", "sms_to": "+33 6 12 34 56 78"}}})
	settings, _ := out["settings"].(map[string]any)
	report, _ := settings["report"].(map[string]any)
	if code != 200 || report["sms_to"] != "+33612345678" || report["channel"] != "both" {
		t.Fatalf("the report goes by e-mail and SMS to the number, stored in international format: %d %v", code, out)
	}

	code, out = h.do(t, "POST", "/api/voice/lines/"+lineID+"/calls", "voice-service", map[string]any{"from": "+33712345678", "call_sid": "CA7"})
	if code != 201 {
		t.Fatalf("start call: %d %v", code, out)
	}
	sid, callID := out["session_id"].(string), out["call_id"].(string)
	for _, ev := range []sessionstore.Event{
		{Type: sessionstore.EventUserMessage, SessionID: sid, AppID: "chat", UserID: "alice", Message: &sessionstore.MessagePayload{Role: "user", Content: "Bonjour, Marc Dupuis, je voudrais un devis pour une cuisine."}},
		{Type: sessionstore.EventAssistantMessage, SessionID: sid, AppID: "chat", UserID: "alice", Message: &sessionstore.MessagePayload{Role: "assistant", Content: "C'est noté, on vous rappelle demain."}},
	} {
		if _, err := d.sessionStore.AppendDurable(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	if code, _ := h.do(t, "POST", "/api/voice/calls/"+callID+"/end", "voice-service", map[string]any{}); code != 200 {
		t.Fatalf("end: %d", code)
	}

	deadline := time.Now().Add(5 * time.Second)
	var sms models.VoiceSMS
	for time.Now().Before(deadline) {
		if d.gdb.First(&sms, "call_id = ?", callID).Error == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if sms.SID != "SM1" || sms.Status != "sent" || sms.From != "Acme" || sms.To != "+33612345678" {
		t.Fatalf("the SMS left under the sender name once the line number refused it: %+v", sms)
	}
	mu.Lock()
	tries := append([]map[string]string{}, sent...)
	mu.Unlock()
	if len(tries) != 2 || tries[0]["from"] != "+33170000009" || tries[1]["from"] != "Acme" {
		t.Fatalf("the line number is tried first, then the sender name: %v", tries)
	}
	if b := tries[1]["body"]; !strings.Contains(b, "+33712345678") || !strings.Contains(b, "cuisine") || !strings.Contains(b, "/workspace?c=chat&session=") {
		t.Fatalf("the SMS says who called, why, and links to the call: %q", b)
	}

}

func TestCallSMSBody_SaysWhoWhyAndWhatNext(t *testing.T) {
	body := callSMSBody(map[string]any{
		"urgency_prefix": "Urgent · ", "tag": "SAV", "caller_name": "Sophie Garnier", "caller_phone": "+33712345678",
		"summary": "Chambre froide en panne.", "next_step": "Rappeler avant 18h", "call_url": "https://fluxrt.dev/team?c=x&session=y",
	})
	want := "Urgent - SAV - Sophie Garnier +33712345678\nChambre froide en panne.\n-> Rappeler avant 18h\nhttps://fluxrt.dev/team?c=x&session=y"
	if body != want {
		t.Fatalf("got %q\nwant %q", body, want)
	}
	if got := callSMSBody(map[string]any{"caller_phone": "—", "next_step": "—", "summary": "Appel bref."}); got != "Appel bref." {
		t.Fatalf("empty fields leave no trace: %q", got)
	}
}

func TestCallSMSBody_NeverCostsMoreThanTwoSegments(t *testing.T) {
	long := strings.Repeat("Le client souhaite être rappelé demain matin pour un devis détaillé de rénovation complète. ", 12)
	vars := map[string]any{
		"tag": "prospect", "caller_name": "Hélène Dubœuf", "caller_phone": "+33712345678", "summary": long,
		"next_step": "Rappeler demain à 9 h", "call_url": "https://fluxrt.dev/team?c=fluxrt-receptionist&session=0b6f3f1e-6a4b-4f3e-9d2a-6f1c2b3a4d5e",
	}
	body := callSMSBody(vars)
	if n := smsSegments(body); n > 2 {
		t.Fatalf("an accented report is cut to two segments, got %d: %q", n, body)
	}
	if !strings.Contains(body, "Hélène Dubœuf +33712345678") || !strings.Contains(body, "Le client souhaite") {
		t.Fatalf("who called and the start of the summary survive the cut: %q", body)
	}
	plain := callSMSBody(map[string]any{"tag": "support", "caller_phone": "+15550100", "summary": strings.Repeat("Printer broken again. ", 30)})
	if n, gsm := smsUnits(plain); !gsm || n > 306 || smsSegments(plain) > 2 {
		t.Fatalf("a plain report uses the full two GSM segments at most: %d units, gsm=%v", n, gsm)
	}
	for text, want := range map[string]int{strings.Repeat("a", 160): 1, strings.Repeat("a", 161): 2, strings.Repeat("é", 70): 1, strings.Repeat("ê", 71): 2, strings.Repeat("€", 80): 1, strings.Repeat("€", 81): 2} {
		if got := smsSegments(text); got != want {
			t.Errorf("%d runes of %q: %d segments, want %d", len([]rune(text)), []rune(text)[0], got, want)
		}
	}
}
