package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

func presenceServer(t *testing.T) (*httptest.Server, func() map[string]map[string]any) {
	var mu sync.Mutex
	got := map[string]map[string]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		key := r.URL.Path
		if a, ok := body["sender_action"].(string); ok {
			key += "#" + a
		}
		got[key] = body
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"success":true}`)
	}))
	t.Cleanup(srv.Close)
	return srv, func() map[string]map[string]any {
		for i := 0; i < 100; i++ {
			mu.Lock()
			n := len(got)
			mu.Unlock()
			if n > 0 {
				time.Sleep(20 * time.Millisecond)
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		mu.Lock()
		defer mu.Unlock()
		out := map[string]map[string]any{}
		for k, v := range got {
			out[k] = v
		}
		return out
	}
}

func TestChannelPresence_TheCustomerSeesTheirMessageReadAndTheAgentTyping(t *testing.T) {
	t.Setenv("FLUXRT_CHANNEL_PRESENCE", "on")
	srv, seen := presenceServer(t)
	t.Setenv("WHATSAPP_API_BASE", srv.URL)
	d := sarahHarness(t).daemon
	d.waPresence(models.WhatsAppLine{ID: "l1", PhoneNumberID: "PN1"}, "33612345678", "wa:wamid.in1")
	got := seen()["/PN1/messages"]
	if got["status"] != "read" || got["message_id"] != "wamid.in1" || fmtAny(got["typing_indicator"]) != fmtAny(map[string]any{"type": "text"}) {
		t.Fatalf("WhatsApp marks the message read and shows typing in one call: %v", got)
	}
}

func TestChannelPresence_SwitchedOffNothingIsSent(t *testing.T) {
	t.Setenv("FLUXRT_CHANNEL_PRESENCE", "")
	srv, seen := presenceServer(t)
	t.Setenv("WHATSAPP_API_BASE", srv.URL)
	d := sarahHarness(t).daemon
	d.waPresence(models.WhatsAppLine{ID: "l1", PhoneNumberID: "PN1"}, "33612345678", "wa:wamid.in1")
	d.metaPresence(models.MetaPage{ID: "p", PageID: "PAGE"}, models.MetaThread{Customer: "PSID"})
	time.Sleep(100 * time.Millisecond)
	if got := seen(); len(got) != 0 {
		t.Fatalf("off, the customer sees nothing new: %v", got)
	}
}
