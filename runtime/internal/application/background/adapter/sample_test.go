package adapter_test

import (
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/background/adapter"
	"github.com/fluxrt/fluxrt/runtime/internal/application/background/channels"
)

func TestEveryArmedAdapterCanBeFiredByHand(t *testing.T) {
	now := time.Date(2026, 8, 14, 9, 0, 0, 0, time.UTC)
	for _, name := range channels.WiredAdapters {
		ev, err := adapter.SampleEvent(name, "probe", now, nil)
		if err != nil {
			t.Fatalf("%s: an armed adapter the user can add must be firable by hand: %v", name, err)
		}
		if ev.Provider != "probe" || ev.Adapter != name {
			t.Fatalf("%s: the event must carry its own identity, got %+v", name, ev)
		}
		if ev.Source == "" {
			t.Fatalf("%s: activation templates read {{event.source}}, it cannot be empty", name)
		}
		if ev.Payload == nil {
			t.Fatalf("%s: activation templates read {{event.payload.*}}, it cannot be nil", name)
		}
		if ev.DedupKey == "" {
			t.Fatalf("%s: without a dedup key two manual runs collapse into one job", name)
		}
	}
}

func TestCronSampleCarriesTheKeyCronReallyEmits(t *testing.T) {
	ev, err := adapter.SampleEvent("cron", "morning", time.Date(2026, 8, 14, 7, 0, 0, 0, time.UTC), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := ev.Payload["scheduled_for"]; !ok {
		t.Fatalf("the cron adapter emits scheduled_for; a manual run that omits it tests a different app: %+v", ev.Payload)
	}
	if ev.Source != "cron" {
		t.Fatalf("the cron adapter sets source=cron, got %q", ev.Source)
	}
}

func TestOverrideReachesThePayloadAndTheMessage(t *testing.T) {
	ev, err := adapter.SampleEvent("webhook", "hook", time.Now(), map[string]any{"message": "ship it", "n": 2})
	if err != nil {
		t.Fatal(err)
	}
	if ev.Payload["n"] != 2 {
		t.Fatalf("a caller-supplied payload must reach the activation: %+v", ev.Payload)
	}
	if ev.Message != "ship it" {
		t.Fatalf("a payload message is what buildMessage falls back to, got %q", ev.Message)
	}
}

func TestAnAdapterNobodyArmsIsRefused(t *testing.T) {
	if _, err := adapter.SampleEvent("smoke_signals", "p", time.Now(), nil); err == nil {
		t.Fatal("firing an adapter the runtime never arms must fail loudly, not invent an event")
	}
}
