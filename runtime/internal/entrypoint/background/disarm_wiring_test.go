package background

import (
	"context"
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/background/adapter/discord"
	"github.com/tidert/tidert/runtime/internal/application/background/adapter/rss"
	"github.com/tidert/tidert/runtime/internal/application/background/adapter/telegram"
	"github.com/tidert/tidert/runtime/internal/application/background/adapter/webhook"
	"github.com/tidert/tidert/runtime/internal/application/background/adapter/whatsapp"
	"github.com/tidert/tidert/runtime/internal/application/background/store"
)

func TestDisarmFunc_ReachesWebhookAndWhatsapp(t *testing.T) {
	wa := webhook.New([]webhook.Provider{{Name: "wh1", Path: "/hook/wh1", Auth: "none"}})
	wsa := whatsapp.New([]whatsapp.Provider{{Name: "wa1", Path: "/wa1"}}, nil)

	disarm := disarmFunc(nil, nil, nil, nil, wsa, wa, nil)

	for _, tt := range []struct {
		adapter, provider string
	}{
		{"webhook", "wh1"},
		{"whatsapp", "wa1"},
	} {
		if _, err := disarm(context.Background(), store.Trigger{Adapter: tt.adapter, Provider: tt.provider}); err != nil {
			t.Fatalf("disarm(%s): %v", tt.adapter, err)
		}
	}

	if wa.Disarm("wh1") {
		t.Error("webhook: disarmFunc did not actually reach webhook.Adapter.Disarm - provider was still armed")
	}
	if wsa.Disarm("wa1") {
		t.Error("whatsapp: disarmFunc did not actually reach whatsapp.Adapter.Disarm - provider was still armed")
	}
}

// Unknown/nil adapters for a given trigger type must not panic - matches
// the existing nil-guard style already used for rss/telegram/discord.
func TestDisarmFunc_NilAdaptersDoNotPanic(t *testing.T) {
	disarm := disarmFunc(nil, (*rss.Adapter)(nil), (*telegram.Adapter)(nil), (*discord.Adapter)(nil), nil, nil, nil)
	for _, adapterName := range []string{"rss", "telegram", "discord", "whatsapp", "webhook", "pieces"} {
		ok, err := disarm(context.Background(), store.Trigger{Adapter: adapterName, Provider: "p"})
		if err != nil {
			t.Fatalf("disarm(%s) with nil adapter must not error, got %v", adapterName, err)
		}
		if ok {
			t.Errorf("disarm(%s) with nil adapter must report nothing cancelled, got ok=true", adapterName)
		}
	}
}
