package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

func TestVoiceLine_ANumberHandedToAnotherAgentKeepsItsSettingsAndRingsTheNewAgent(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	h.mux.With(authMiddleware).Patch("/api/voice/lines/{line_id}", d.updateVoiceLine)
	t.Setenv("TWILIO_ACCOUNT_SID", "AC1")
	t.Setenv("TWILIO_AUTH_TOKEN", "twilio-secret")

	sales := filepath.Join(t.TempDir(), "sales")
	writeMinimalAppForHarness(t, sales, "sales")
	if code, out := h.do(t, "POST", "/api/apps/install", "alice", map[string]any{"source": sales}); code != http.StatusOK {
		t.Fatalf("install sales: %d %v", code, out)
	}

	code, out := h.do(t, "POST", "/api/voice/lines", "alice", map[string]any{
		"app_id": "chat", "identity": "sarah", "language": "fr",
		"settings": map[string]any{"transfer_to": map[string]string{"Alex": "+33 6 11 22 33 44"}, "report": map[string]any{"channel": "none"}},
	})
	if code != 201 {
		t.Fatalf("create line: %d %v", code, out)
	}
	lineID := out["id"].(string)
	if err := d.gdb.Model(&models.VoiceLine{}).Where("id = ?", lineID).Updates(map[string]any{"number": "+33170000009", "country": "FR"}).Error; err != nil {
		t.Fatal(err)
	}

	ring := func(sid string) string {
		form := url.Values{"To": {"+33170000009"}, "From": {"+33712345678"}, "CallSid": {sid}}
		req := httptest.NewRequest("POST", "/api/public/voice/twilio/incoming", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-Twilio-Signature", twilioSignature("twilio-secret", "https://daemon.example.com/api/public/voice/twilio/incoming", form))
		rec := httptest.NewRecorder()
		h.mux.ServeHTTP(rec, req)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), "<Stream") {
			t.Fatalf("the number answers: %d %s", rec.Code, rec.Body.String())
		}
		code, out := h.do(t, "POST", "/api/voice/lines/"+lineID+"/calls", "voice-service", map[string]any{"from": "+33712345678", "call_sid": sid})
		if code != 201 {
			t.Fatalf("start call: %d %v", code, out)
		}
		if code, _ := h.do(t, "POST", "/api/voice/calls/"+out["call_id"].(string)+"/end", "voice-service", map[string]any{}); code != 200 {
			t.Fatalf("end call: %d", code)
		}
		return out["call_id"].(string)
	}

	before := ring("CA1")

	if code, out := h.do(t, "PATCH", "/api/voice/lines/"+lineID, "alice", map[string]any{"app_id": "ghost", "identity": ""}); code != 400 {
		t.Fatalf("an agent that is not installed is refused: %d %v", code, out)
	}
	if code, out := h.do(t, "PATCH", "/api/voice/lines/"+lineID, "bob", map[string]any{"app_id": "sales", "identity": ""}); code == 200 {
		t.Fatalf("someone else cannot take the number: %d %v", code, out)
	}
	code, out = h.do(t, "PATCH", "/api/voice/lines/"+lineID, "alice", map[string]any{"app_id": "sales", "identity": ""})
	if code != 200 || out["app_id"] != "sales" {
		t.Fatalf("the number is handed to sales: %d %v", code, out)
	}

	code, out = h.do(t, "GET", "/api/voice/lines", "alice", nil)
	if code != 200 {
		t.Fatalf("list: %d %v", code, out)
	}
	lines := out["lines"].([]any)
	if len(lines) != 1 {
		t.Fatalf("still one number: %v", lines)
	}
	line := lines[0].(map[string]any)
	settings, _ := line["settings"].(map[string]any)
	transfer, _ := settings["transfer_to"].(map[string]any)
	report, _ := settings["report"].(map[string]any)
	if line["app_id"] != "sales" || line["number"] != "+33170000009" || transfer["Alex"] == nil || report["channel"] != "none" {
		t.Fatalf("the number keeps its own settings under the new agent: %v", line)
	}

	after := ring("CA2")
	var first, second models.VoiceCall
	d.gdb.First(&first, "id = ?", before)
	d.gdb.First(&second, "id = ?", after)
	if first.AppID != "chat" {
		t.Errorf("an earlier call stays with the agent that took it: %q", first.AppID)
	}
	if second.AppID != "sales" {
		t.Errorf("the next call rings the new agent: %q", second.AppID)
	}
	if owner, app, err := d.sessionOwnerApp(second.SessionID); err != nil || app != "sales" || owner != "alice" {
		t.Errorf("the conversation opens in the new agent: %q %q %v", owner, app, err)
	}

	if n := d.appPhoneNumbers(t.Context(), "alice", "chat"); len(n) != 0 {
		t.Errorf("the old agent no longer holds the number: %v", n)
	}
	if n := d.appPhoneNumbers(t.Context(), "alice", "sales"); len(n) != 1 {
		t.Errorf("the new agent holds it: %v", n)
	}
	if code, out := h.do(t, "POST", "/api/apps/sales/uninstall", "alice", map[string]any{}); code != http.StatusConflict {
		t.Errorf("the agent now answering the paid number cannot be uninstalled: %d %v", code, out)
	}
}
