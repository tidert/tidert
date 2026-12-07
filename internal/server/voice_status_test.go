package server

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func TestVoiceStatus_SaysWhatTheServerStillNeeds(t *testing.T) {
	t.Setenv("TWILIO_ACCOUNT_SID", "")
	t.Setenv("TWILIO_AUTH_TOKEN", "")
	d := &Daemon{}
	rec := httptest.NewRecorder()
	d.voiceStatus(rec, httptest.NewRequest("GET", "/api/voice/status", nil).WithContext(withUserID(context.Background(), "u1")))
	var got struct {
		Ready   bool     `json:"ready"`
		Missing []string `json:"missing"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if rec.Code != 200 || got.Ready || len(got.Missing) != 2 {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body.String())
	}
}
