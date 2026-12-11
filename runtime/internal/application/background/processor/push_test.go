package processor

import (
	"context"
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/background/adapter"
	"github.com/tidert/tidert/runtime/internal/application/background/channels"
)

func pushProc(ad adapter.Adapter) *ChannelProcessor {
	reg := adapter.NewRegistry()
	reg.Register(ad)
	return &ChannelProcessor{registry: reg, log: discard()}
}

func TestDeliverReply_PushDestination(t *testing.T) {
	ad := &fakeAdapter{}
	p := pushProc(ad)

	ev := adapter.Event{Adapter: "webhook"}
	act := channels.Activation{
		Deliver: &channels.Destination{Adapter: "fake", Ref: map[string]any{"provider": "dc", "channel_id": "42"}},
	}
	p.deliverReply(context.Background(), ev, act, TriggerSpec{}, "Build #7 ✅")

	if len(ad.sent) != 1 || ad.sent[0] != "Build #7 ✅" {
		t.Fatalf("push not delivered: %+v", ad.sent)
	}
	if ad.toRef[0]["channel_id"] != "42" {
		t.Fatalf("wrong destination ref: %+v", ad.toRef[0])
	}
}

func TestDeliverReply_ReactiveFallback(t *testing.T) {
	ad := &fakeAdapter{}
	p := pushProc(ad)

	ev := adapter.Event{Adapter: "fake", ReplyRef: map[string]any{"channel_id": "99"}}
	p.deliverReply(context.Background(), ev, channels.Activation{}, TriggerSpec{}, "hi back")

	if len(ad.sent) != 1 || ad.sent[0] != "hi back" || ad.toRef[0]["channel_id"] != "99" {
		t.Fatalf("reactive reply wrong: sent=%+v ref=%+v", ad.sent, ad.toRef)
	}
}

func TestDeliverReply_NoTargetNoSend(t *testing.T) {
	ad := &fakeAdapter{}
	p := pushProc(ad)
	p.deliverReply(context.Background(), adapter.Event{Adapter: "webhook"}, channels.Activation{}, TriggerSpec{}, "orphan")
	if len(ad.sent) != 0 {
		t.Fatalf("nothing should be sent without a destination: %+v", ad.sent)
	}
}
