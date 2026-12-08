package meta_test

import (
	"context"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime/context/meta"
)

func TestRequestConnection_ShowsConnectCardAndWaits(t *testing.T) {
	br := &fakeAskUser{reply: "CONNECTED: gmail"}
	d := &meta.MetaDispatcher{AskUser: br}
	out := d.Dispatch(context.Background(), runtime.ToolInvocation{
		Name:      "context_builder.request_connection",
		SessionID: "s1",
		Args:      map[string]any{"connector": " gmail ", "reason": "So it can read your emails"},
	})
	body := decodeJSONOutcome(t, out)
	if body["connector"] != "gmail" || body["result"] != "CONNECTED: gmail" {
		t.Fatalf("outcome = %+v", body)
	}
	if br.last.ResponseType != "connect" || br.last.Connector != "gmail" || br.last.Question != "So it can read your emails" || br.last.SessionID != "s1" {
		t.Fatalf("card request = %+v", br.last)
	}
}

func TestRequestSecret_MaskedFieldCardAndKeyValidation(t *testing.T) {
	br := &fakeAskUser{reply: "SAVED: STRIPE_API_KEY"}
	d := &meta.MetaDispatcher{AskUser: br}
	out := d.Dispatch(context.Background(), runtime.ToolInvocation{
		Name:      "context_builder.request_secret",
		SessionID: "s1",
		Args:      map[string]any{"key": " stripe_api_key ", "label": "Your Stripe key", "reason": "To charge customers", "help_url": "https://dashboard.stripe.com/apikeys"},
	})
	body := decodeJSONOutcome(t, out)
	if body["key"] != "STRIPE_API_KEY" || body["result"] != "SAVED: STRIPE_API_KEY" {
		t.Fatalf("outcome = %+v", body)
	}
	if br.last.ResponseType != "secret" || br.last.SecretKey != "STRIPE_API_KEY" || br.last.Placeholder != "Your Stripe key" || br.last.HelpURL == "" {
		t.Fatalf("card request = %+v", br.last)
	}
	for _, bad := range []string{"", "1KEY", "my key", "K"} {
		if out := d.Dispatch(context.Background(), runtime.ToolInvocation{
			Name: "context_builder.request_secret",
			Args: map[string]any{"key": bad, "label": "x", "reason": "x"},
		}); out.Status != "errored" {
			t.Errorf("key %q must be refused", bad)
		}
	}
}

func TestRequestConnection_RequiresConnectorAndBridge(t *testing.T) {
	d := &meta.MetaDispatcher{AskUser: &fakeAskUser{}}
	if out := d.Dispatch(context.Background(), runtime.ToolInvocation{
		Name: "context_builder.request_connection",
		Args: map[string]any{"reason": "x"},
	}); out.Status != "errored" {
		t.Error("missing connector must error")
	}
	if out := (&meta.MetaDispatcher{}).Dispatch(context.Background(), runtime.ToolInvocation{
		Name: "context_builder.request_connection",
		Args: map[string]any{"connector": "gmail", "reason": "x"},
	}); out.Status != "errored" {
		t.Error("no bridge must error")
	}
}
