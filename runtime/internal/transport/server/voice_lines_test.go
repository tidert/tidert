package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
	"github.com/tidert/tidert/runtime/internal/platform/config"
)

func aliceIsAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-User-ID") == "alice" {
			r = r.WithContext(withClaims(r.Context(), &VerifierClaims{Roles: []string{"admin"}}))
		}
		next.ServeHTTP(w, r)
	})
}

func voiceHarness(t *testing.T) *appMgrHarness {
	t.Helper()
	h, _ := teamChannelHarness(t)
	d := h.daemon
	if err := d.gdb.AutoMigrate(&models.AgentIdentity{}, &models.VoiceLine{}, &models.VoiceCall{}); err != nil {
		t.Fatal(err)
	}
	if err := d.gdb.Create(&models.AgentIdentity{ID: "id-sarah", OwnerScope: "user:alice", Handle: "sarah", Name: "Sarah", AppID: "chat", CreatedBy: "alice"}).Error; err != nil {
		t.Fatal(err)
	}
	if d.cfg == nil {
		d.cfg = &config.Config{}
	}
	d.cfg.Voice.PublicURL = "https://daemon.example.com"
	d.cfg.Voice.StreamURL = "wss://voice.example.com/twilio"
	h.mux.Post("/api/public/voice/{carrier}/incoming", d.voiceIncoming)
	h.mux.Group(func(r chi.Router) {
		r.Use(aliceIsAdmin)
		r.Use(authMiddleware)
		r.Post("/api/voice/lines", d.createVoiceLine)
		r.Get("/api/voice/lines", d.listVoiceLines)
		r.Post("/api/voice/lines/{line_id}/calls", d.startVoiceCall)
		r.Post("/api/voice/calls/{call_id}/end", d.endVoiceCall)
	})
	return h
}

func TestVoiceLines_AnAgentAnswersTheCompanyPhone(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	ctx := context.Background()
	saved := callEndedHooks
	t.Cleanup(func() { callEndedHooks = saved })
	ended := 0
	callEndedHooks = []callEndedHook{func(_ *Daemon, _ context.Context, _ *models.VoiceLine, call *models.VoiceCall, _ voiceSettings, _ map[string]string) (string, error) {
		ended++
		return "follow-up-of-" + call.ID, nil
	}}

	code, out := h.do(t, "POST", "/api/voice/lines", "alice", map[string]any{"app_id": "chat", "identity": "@nobody"})
	if code != 400 || !strings.Contains(out["message"].(string)+out["error"].(string), "nobody") {
		t.Fatalf("unknown agent: %d %v", code, out)
	}
	code, out = h.do(t, "POST", "/api/voice/lines", "alice", map[string]any{"app_id": "chat", "carrier": "pigeon"})
	if code != 400 || !strings.Contains(fmt.Sprint(out), "twilio") {
		t.Fatalf("unknown carrier lists the known ones: %d %v", code, out)
	}
	code, out = h.do(t, "POST", "/api/voice/lines", "alice", map[string]any{"app_id": "chat", "settings": map[string]any{"opening": "Hello {nickname}"}})
	if code != 400 || !strings.Contains(fmt.Sprint(out), "{nickname}") {
		t.Fatalf("unknown variable: %d %v", code, out)
	}
	code, out = h.do(t, "POST", "/api/voice/lines", "alice", map[string]any{
		"app_id": "chat", "identity": "sarah", "channel_app": "team-x", "language": "fr", "voice": "fr",
		"settings": map[string]any{
			"opening":    "Boulangerie Martin, {agent} à votre écoute.",
			"after_call": map[string]any{"title": "Rappeler {caller} ({time})"},
		},
	})
	if code != 201 {
		t.Fatalf("create: %d %v", code, out)
	}
	lineID := out["id"].(string)
	if err := d.gdb.Model(&models.VoiceLine{}).Where("id = ?", lineID).Update("number", "+33170000001").Error; err != nil {
		t.Fatal(err)
	}

	t.Setenv("TWILIO_AUTH_TOKEN", "twilio-secret")
	form := url.Values{"To": {"+33170000001"}, "From": {"+33612345678"}, "CallSid": {"CA1"}}
	post := func(sign bool, f url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/public/voice/twilio/incoming", strings.NewReader(f.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if sign {
			req.Header.Set("X-Twilio-Signature", twilioSignature("twilio-secret", "https://daemon.example.com/api/public/voice/twilio/incoming", f))
		}
		rec := httptest.NewRecorder()
		h.mux.ServeHTTP(rec, req)
		return rec
	}
	if rec := post(false, form); rec.Code != http.StatusForbidden {
		t.Fatalf("an unsigned webhook is refused: %d", rec.Code)
	}
	rec := post(true, form)
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, `<Stream url="wss://voice.example.com/twilio">`) ||
		!strings.Contains(body, `<Parameter name="line" value="`+lineID+`">`) || !strings.Contains(body, `value="+33612345678"`) {
		t.Fatalf("TwiML: %d %s", rec.Code, body)
	}
	other := url.Values{"To": {"+33170009999"}, "From": {"+33600000000"}}
	if rec := post(true, other); !strings.Contains(rec.Body.String(), "<Hangup>") {
		t.Fatalf("an unknown number hangs up politely: %s", rec.Body.String())
	}

	code, out = h.do(t, "POST", "/api/voice/lines/"+lineID+"/calls", "voice-service", map[string]any{"from": "+33612345678", "call_sid": "CA1"})
	if code != 201 || out["user_id"] != "alice" || out["app_id"] != "chat" || out["language"] != "fr" {
		t.Fatalf("start call: %d %v", code, out)
	}
	sid, callID := out["session_id"].(string), out["call_id"].(string)
	var bound models.SessionIdentity
	if err := d.gdb.First(&bound, "session_id = ?", sid).Error; err != nil || bound.UserID != "alice" || bound.IdentityID != "id-sarah" {
		t.Fatalf("the call runs as the customer, answered by Sarah: %+v %v", bound, err)
	}
	st, err := d.sessionStore.State(sid)
	if err != nil {
		t.Fatal(err)
	}
	st.RLock()
	owner, extra := st.UserID, st.ContextExtra
	st.RUnlock()
	if owner != "alice" || !strings.Contains(extra, "Tu réponds à un appel") || !strings.Contains(extra, "+33612345678") {
		t.Fatalf("session: owner=%s context=%s", owner, extra)
	}
	if out["opening"] != "Boulangerie Martin, Sarah à votre écoute. Vous parlez avec un assistant virtuel." {
		t.Fatalf("the opening is rendered with the agent's name: %v", out["opening"])
	}

	for _, ev := range []sessionstore.Event{
		{Type: sessionstore.EventUserMessage, SessionID: sid, AppID: "chat", UserID: "alice", Message: &sessionstore.MessagePayload{Role: "user", Content: "Bonjour, je voudrais commander 30 croissants pour samedi."}},
		{Type: sessionstore.EventAssistantMessage, SessionID: sid, AppID: "chat", UserID: "alice", Message: &sessionstore.MessagePayload{Role: "assistant", Content: "Très bien, je note 30 croissants pour samedi et on vous rappelle pour confirmer."}},
	} {
		if _, err := d.sessionStore.AppendDurable(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(50 * time.Millisecond)
	code, out = h.do(t, "POST", "/api/voice/calls/"+callID+"/end", "voice-service", map[string]any{})
	if code != 200 {
		t.Fatalf("end: %d %v", code, out)
	}
	var call models.VoiceCall
	d.gdb.First(&call, "id = ?", callID)
	if call.Status != "ended" || !strings.Contains(call.Transcript, "Agent : Boulangerie Martin, Sarah à votre écoute. Vous parlez avec un assistant virtuel.\nAppelant : Bonjour, je voudrais commander 30 croissants") || call.FollowUpTask != "follow-up-of-"+call.ID {
		t.Fatalf("call: %+v", call)
	}

	if code, _ := h.do(t, "POST", "/api/voice/calls/"+callID+"/end", "voice-service", map[string]any{}); code != 200 {
		t.Fatal("ending twice is harmless")
	}
	if ended != 1 {
		t.Fatalf("an app hears of a call's end once, got %d", ended)
	}
}

func TestVoiceLines_ANumberIsBoughtAndWiredInOneClick(t *testing.T) {
	h := voiceHarness(t)
	h.mux.Group(func(r chi.Router) {
		r.Use(aliceIsAdmin)
		r.Use(authMiddleware)
		r.Post("/api/voice/lines/{line_id}/number", h.daemon.assignVoiceNumber)
		r.Delete("/api/voice/lines/{line_id}/number", h.daemon.releaseVoiceNumber)
	})
	var boughtForm url.Values
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/AvailablePhoneNumbers/FR/Local.json"):
			_, _ = w.Write([]byte(`{"available_phone_numbers":[{"phone_number":"+33170000042"}]}`))
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/IncomingPhoneNumbers.json"):
			_ = r.ParseForm()
			boughtForm = r.PostForm
			_, _ = w.Write([]byte(`{"sid":"PN42","phone_number":"+33170000042"}`))
		case r.Method == "DELETE" && strings.HasSuffix(r.URL.Path, "/IncomingPhoneNumbers/PN42.json"):
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "unexpected "+r.Method+" "+r.URL.Path, 400)
		}
	}))
	defer fake.Close()
	t.Setenv("TWILIO_ACCOUNT_SID", "AC1")
	t.Setenv("TWILIO_AUTH_TOKEN", "tok")
	t.Setenv("TWILIO_API_BASE", fake.URL)

	_, out := h.do(t, "POST", "/api/voice/lines", "alice", map[string]any{"app_id": "chat", "identity": "sarah"})
	if code, _ := h.do(t, "POST", "/api/voice/lines/"+out["id"].(string)+"/number", "alice", map[string]any{}); code != 400 {
		t.Fatal("no country, no server default: the country is asked")
	}
	id := out["id"].(string)
	code, out := h.do(t, "POST", "/api/voice/lines/"+id+"/number", "alice", map[string]any{"country": "FR"})
	if code != 200 || out["number"] != "+33170000042" || boughtForm.Get("VoiceUrl") != "https://daemon.example.com/api/public/voice/twilio/incoming" {
		t.Fatalf("assign: %d %v %v", code, out, boughtForm)
	}
	if code, _ := h.do(t, "POST", "/api/voice/lines/"+id+"/number", "alice", map[string]any{}); code != 409 {
		t.Fatal("a line keeps its number")
	}
	if code, _ := h.do(t, "DELETE", "/api/voice/lines/"+id+"/number", "alice", nil); code != 400 {
		t.Fatal("releasing needs an explicit confirmation")
	}
	code, out = h.do(t, "DELETE", "/api/voice/lines/"+id+"/number", "alice", map[string]any{"confirm": true})
	if code != 200 || out["number"] != "" || out["enabled"] != false {
		t.Fatalf("release: %d %v", code, out)
	}
	if code, _ := h.do(t, "POST", "/api/voice/lines/"+id+"/number", "bob", map[string]any{}); code != 404 {
		t.Fatal("nobody else can touch this line")
	}
}

func TestVoiceLines_DefaultsAreOnlyExamples(t *testing.T) {
	fr := effectiveVoiceSettings(&models.VoiceLine{Language: "fr-FR", ChannelApp: "team"}, nil)
	en := effectiveVoiceSettings(&models.VoiceLine{Language: "xx"}, nil)
	if fr.CallerLabel != "Appelant" || fr.AfterCall.Action != "task" || en.CallerLabel != "Caller" || en.AfterCall.Action != "notify" {
		t.Fatalf("fr=%+v en=%+v", fr, en)
	}
	own := effectiveVoiceSettings(&models.VoiceLine{Language: "fr", ChannelApp: "team",
		Settings: `{"caller_label":"Client","after_call":{"action":"none"},"record":{"board":"Appels","fields":{"Numéro":"{caller}"}}}`}, nil)
	if own.CallerLabel != "Client" || own.AfterCall.Action != "none" || own.AfterCall.Title != "Suivi de l'appel de {caller}" || own.Record.Fields["Numéro"] != "{caller}" {
		t.Fatalf("own settings win, examples fill the rest: %+v", own)
	}
	if got := renderCallText("{caller} a appelé le {date}, {unknown}", map[string]string{"caller": "+331", "date": "2026-09-25"}); got != "+331 a appelé le 2026-09-25, {unknown}" {
		t.Fatal(got)
	}
}

func TestVoiceLines_TheAppDefinesTheAgentTheLineAdjustsIt(t *testing.T) {
	app := &schema.VoiceBlock{Language: "fr", Opening: "Cabinet Durand, bonjour.", CallerLabel: "Patient",
		AfterCall: &schema.VoiceAfterCall{Title: "Rappeler {caller}"}, Record: &schema.VoiceRecord{Board: "Appels"}}
	s := effectiveVoiceSettings(&models.VoiceLine{ChannelApp: "team"}, app)
	if s.Opening != "Cabinet Durand, bonjour." || s.CallerLabel != "Patient" || s.AgentLabel != "Agent" ||
		s.AfterCall.Title != "Rappeler {caller}" || s.AfterCall.Action != "task" || s.Record.Board != "Appels" || !strings.HasPrefix(s.Instructions, "Tu réponds") {
		t.Fatalf("app over examples: %+v", s)
	}
	s = effectiveVoiceSettings(&models.VoiceLine{ChannelApp: "team", Settings: `{"opening":"Cabinet Durand, site de Lyon, bonjour."}`}, app)
	if s.Opening != "Cabinet Durand, site de Lyon, bonjour." || s.CallerLabel != "Patient" {
		t.Fatalf("line over app: %+v", s)
	}
	if lineLanguage(&models.VoiceLine{}, app) != "fr" || lineLanguage(&models.VoiceLine{Language: "en"}, app) != "en" {
		t.Fatal("language layering")
	}
}

func TestVoiceLines_ABrowserTestCallFollowsTheRealCallPath(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	ctx := context.Background()
	h.mux.Group(func(r chi.Router) {
		r.Use(authMiddleware)
		r.Post("/api/voice/test-calls", d.startTestCall)
		r.Post("/api/voice/test-calls/{call_id}/end", d.endTestCall)
	})
	code, out := h.do(t, "POST", "/api/voice/test-calls", "alice", map[string]any{"app_id": "chat", "identity": "sarah", "channel_app": "team-x", "language": "fr"})
	if code != 201 || out["ticket"] == "" || out["stream_path"] != "/api/public/voice/stream" {
		t.Fatalf("start: %d %v", code, out)
	}
	ticket, callID, sid := out["ticket"].(string), out["call_id"].(string), out["session_id"].(string)
	got, ok := takeVoiceTicket(ticket)
	if !ok || got.userID != "alice" || got.sessionID != sid || got.params.Get("language") != "fr" {
		t.Fatalf("ticket: %+v %v", got, ok)
	}
	if _, again := takeVoiceTicket(ticket); again {
		t.Fatal("a ticket opens one call only")
	}
	if _, err := d.sessionStore.AppendDurable(ctx, sessionstore.Event{Type: sessionstore.EventUserMessage, SessionID: sid, AppID: "chat", UserID: "alice",
		Message: &sessionstore.MessagePayload{Role: "user", Content: "Je voudrais un rendez-vous jeudi."}}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if code, _ := h.do(t, "POST", "/api/voice/test-calls/"+callID+"/end", "bob", map[string]any{}); code != 404 {
		t.Fatal("only the caller ends the test call")
	}
	code, out = h.do(t, "POST", "/api/voice/test-calls/"+callID+"/end", "alice", map[string]any{})
	call, _ := out["call"].(map[string]any)
	if code != 200 || call["Status"] != "ended" || !strings.Contains(fmt.Sprint(call["Transcript"]), "rendez-vous jeudi") || (call["FollowUpTask"] != "") != (len(callEndedHooks) > 0) {
		t.Fatalf("end: %d %v", code, out)
	}
}

func TestVoiceLines_TwoCustomersOfTheSameAgentNeverSeeEachOther(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	ctx := context.Background()
	for _, l := range []models.VoiceLine{
		{ID: "line-a", UserID: "alice", AppID: "chat", Carrier: "twilio", Number: "+33100000001", Enabled: true, Settings: `{"opening":"Cabinet Alice, bonjour."}`},
		{ID: "line-b", UserID: "bob", AppID: "chat", Carrier: "twilio", Number: "+33100000002", Enabled: true, Settings: `{"opening":"Garage Bob, bonjour."}`},
	} {
		if err := d.gdb.Create(&l).Error; err != nil {
			t.Fatal(err)
		}
	}
	start := func(line string) map[string]any {
		code, out := h.do(t, "POST", "/api/voice/lines/"+line+"/calls", "voice-service", map[string]any{"from": "+33611111111", "call_sid": "CA-" + line})
		if code != 201 {
			t.Fatalf("start %s: %d %v", line, code, out)
		}
		return out
	}
	a := start("line-a")
	if a["user_id"] != "alice" || !strings.HasPrefix(a["opening"].(string), "Cabinet Alice") {
		t.Fatalf("alice's number answers as alice: %v", a)
	}
	st, err := d.sessionStore.State(a["session_id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	st.RLock()
	owner := st.UserID
	st.RUnlock()
	if owner != "alice" {
		t.Fatalf("the call on alice's number belongs to %s", owner)
	}
	var callA models.VoiceCall
	d.gdb.First(&callA, "id = ?", a["call_id"])
	callA.Transcript = "Appelant : c'est pour le dossier secret d'Alice"
	callA.Status = "ended"
	d.gdb.Save(&callA)

	b := start("line-b")
	if b["user_id"] != "bob" || !strings.HasPrefix(b["opening"].(string), "Garage Bob") || b["greeting"] == "personal" {
		t.Fatalf("the same caller on bob's number is new to bob: %v", b)
	}
	st, _ = d.sessionStore.State(b["session_id"].(string))
	st.RLock()
	owner, extra := st.UserID, st.ContextExtra
	st.RUnlock()
	if owner != "bob" || strings.Contains(extra, "Alice") {
		t.Fatalf("bob's call leaks alice's data: owner=%s context=%s", owner, extra)
	}
	if calls := d.previousCalls(ctx, &models.VoiceLine{UserID: "bob", AppID: "chat"}, "tel:+33611111111", 5); len(calls) != 0 {
		t.Fatalf("bob sees alice's calls: %v", calls)
	}
}

func TestVoiceLines_ALivePhoneCallCanBeTransferred(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	if err := d.gdb.Create(&models.VoiceLine{ID: "line-t", UserID: "erin", AppID: "chat", Carrier: "twilio", Number: "+33100000004", Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	if err := d.gdb.Create(&models.VoiceCall{ID: "call-t", LineID: "line-t", UserID: "erin", AppID: "chat", SessionID: "sess-t", CallSID: "CA77", Status: "in_progress", StartedAt: time.Now().UTC()}).Error; err != nil {
		t.Fatal(err)
	}
	actions := d.transferActions(context.Background(), "sess-t", map[string]string{"Accueil": "+33612345678"}, "")
	if len(actions) != 1 || actions[0].Spec.Name != "transfer_call" {
		t.Fatalf("a live phone call must offer the transfer, got %d actions", len(actions))
	}
	props := actions[0].Spec.Parameters["properties"].(map[string]any)
	if _, ok := props["summary"]; !ok {
		t.Fatal("the transfer asks the agent for a summary for the person who picks up")
	}
}

func TestVoiceLines_ALineChoosesWhoItsCallsGoTo(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	own, _ := json.Marshal(voiceSettings{TransferTo: map[string]string{"Alex": "+33611111111"}})
	if err := d.gdb.Create(&models.VoiceLine{ID: "line-u", UserID: "erin", AppID: "chat", Carrier: "twilio", Number: "+33100000005", Enabled: true, Settings: string(own)}).Error; err != nil {
		t.Fatal(err)
	}
	if err := d.gdb.Create(&models.VoiceCall{ID: "call-u", LineID: "line-u", UserID: "erin", AppID: "chat", SessionID: "sess-u", CallSID: "CA78", Status: "in_progress", StartedAt: time.Now().UTC()}).Error; err != nil {
		t.Fatal(err)
	}
	actions := d.transferActions(context.Background(), "sess-u", map[string]string{"Accueil": "+33612345678"}, "")
	if len(actions) != 1 || !strings.Contains(actions[0].Spec.Description, "Available: Alex.") {
		t.Fatalf("the line's own people replace the app's, got %+v", actions)
	}
	if _, err := actions[0].Check(`{"to":"Accueil","summary":"x"}`); err == nil {
		t.Fatal("a destination the line does not list must be refused")
	}
}

func TestVoiceLines_TransferSettingsAreChecked(t *testing.T) {
	d := &Daemon{}
	l := &models.VoiceLine{}
	if err := d.validateVoiceSettings(nil, "u", l, voiceSettings{TransferTo: map[string]string{"Alex": "pas un numéro"}}); err == nil {
		t.Fatal("a transfer to something that is not a phone number must be refused")
	}
	if err := d.validateVoiceSettings(nil, "u", l, voiceSettings{TransferTo: map[string]string{"Alex": "06 11 22 33 44", "Compta": "+33 4 12 34 56 78"}}); err != nil {
		t.Fatal(err)
	}
}
