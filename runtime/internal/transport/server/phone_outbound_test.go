package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

func TestPhone_AnAgentCallsACustomerAndThePhoneAgentKnowsWhy(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	ctx := context.Background()
	if err := d.gdb.AutoMigrate(&models.VoiceDial{}, &models.VoiceCall{}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	sent := map[string]url.Values{}
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		form, _ := url.ParseQuery(string(raw))
		mu.Lock()
		sent[r.URL.Path] = form
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/Calls.json") {
			_, _ = io.WriteString(w, `{"sid":"CAout1"}`)
			return
		}
		_, _ = io.WriteString(w, `{"sid":"SM1"}`)
	}))
	defer fake.Close()
	t.Setenv("TWILIO_ACCOUNT_SID", "AC1")
	t.Setenv("TWILIO_AUTH_TOKEN", "tok")
	t.Setenv("TWILIO_API_BASE", fake.URL)

	b := phoneBackend{d: d}
	if _, err := b.Call(ctx, "alice", "", "+33612345678", "", "Rappeler"); err == nil || !strings.Contains(err.Error(), "no phone line") {
		t.Fatalf("without a line the owner is told where to open one: %v", err)
	}
	if err := d.gdb.Create(&models.VoiceLine{ID: "line-1", UserID: "alice", Carrier: "twilio", Number: "+33170000001", AppID: "chat", Identity: "sarah", Enabled: true, Country: "FR"}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := b.Call(ctx, "alice", "", "06 12 34 56 78", "", "Rappeler"); err == nil || !strings.Contains(err.Error(), "international") {
		t.Fatalf("a number without its country code is refused: %v", err)
	}
	if _, err := b.Call(ctx, "bob", "", "+33612345678", "", "Rappeler"); err == nil {
		t.Fatal("another workspace cannot call from this line")
	}
	out, err := b.Call(ctx, "alice", "", "+33 6 12 34 56 78", "Léa Martin", "Confirmer son rendez-vous de jeudi 10h au salon.")
	if err != nil {
		t.Fatal(err)
	}
	dialID, _ := out["call"].(string)
	form := sent["/2010-04-01/Accounts/AC1/Calls.json"]
	if form.Get("To") != "+33612345678" || form.Get("From") != "+33170000001" || form.Get("Url") != "https://daemon.example.com/api/public/voice/twilio/outgoing/"+dialID {
		t.Fatalf("Twilio calls the customer from the company line and asks the daemon what to do when they answer: %v", form)
	}

	answer := func(id string, f url.Values) *httptest.ResponseRecorder {
		path := "/api/public/voice/twilio/outgoing/" + id
		req := httptest.NewRequest("POST", path, strings.NewReader(f.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-Twilio-Signature", twilioSignature("tok", "https://daemon.example.com"+path, f))
		rec := httptest.NewRecorder()
		h.mux.ServeHTTP(rec, req)
		return rec
	}
	h.mux.Post("/api/public/voice/{carrier}/outgoing/{dial_id}", d.voiceOutgoing)
	rec := answer(dialID, url.Values{"CallSid": {"CAout1"}, "AnsweredBy": {"human"}})
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, `<Stream url="wss://voice.example.com/twilio">`) || !strings.Contains(body, dialID) || !strings.Contains(body, "+33612345678") {
		t.Fatalf("when the customer picks up, the call is bridged to the phone agent: %d %s", rec.Code, body)
	}
	if rec := answer(dialID, url.Values{"CallSid": {"CAout1"}}); strings.Contains(rec.Body.String(), "<Stream") {
		t.Fatalf("an answered call is bridged once: %s", rec.Body.String())
	}

	code, started := h.do(t, "POST", "/api/voice/lines/line-1/calls", "alice", map[string]any{"from": "+33612345678", "call_sid": "CAout1", "dial": dialID})
	if code != 201 || started["greeting"] != "personal" {
		t.Fatalf("the phone agent speaks first on an outgoing call: %d %v", code, started)
	}
	var call models.VoiceCall
	d.gdb.Where(&models.VoiceCall{CallSID: "CAout1"}).First(&call)
	if call.Direction != "outbound" {
		t.Fatalf("the call is recorded as outgoing: %+v", call)
	}
	st, err := d.sessionStore.State(call.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	st.RLock()
	extra := st.ContextExtra
	st.RUnlock()
	if !strings.Contains(extra, "OUTGOING CALL") || !strings.Contains(extra, "Confirmer son rendez-vous de jeudi 10h") || !strings.Contains(extra, "Léa Martin") {
		t.Fatalf("the phone agent knows whom it calls and why: %s", extra)
	}

	machine, _ := b.Call(ctx, "alice", "", "+33699999999", "", "Relancer une facture.")
	if rec := answer(machine["call"].(string), url.Values{"CallSid": {"CAout2"}, "AnsweredBy": {"machine_start"}}); strings.Contains(rec.Body.String(), "<Stream") {
		t.Fatalf("an answering machine is not talked to: %s", rec.Body.String())
	}
	var vm models.VoiceDial
	d.gdb.First(&vm, "id = ?", machine["call"])
	if vm.Status != "voicemail" {
		t.Fatalf("the dial says it reached a voicemail: %+v", vm)
	}

	if _, err := b.SMS(ctx, "alice", "", "+33612345678", strings.Repeat("a", 301)); err == nil {
		t.Fatal("a text message stays short")
	}
	if _, err := b.SMS(ctx, "alice", "", "+33612345678", "Boulangerie Martin : votre commande est prête."); err != nil {
		t.Fatal(err)
	}
	sms := sent["/2010-04-01/Accounts/AC1/Messages.json"]
	if sms.Get("From") != "+33170000001" || sms.Get("To") != "+33612345678" || !strings.Contains(sms.Get("Body"), "commande est prête") {
		t.Fatalf("the text leaves from the company line: %v", sms)
	}
}
