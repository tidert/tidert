package processor

import (
	"context"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/background/adapter"
	"github.com/fluxrt/fluxrt/runtime/internal/application/background/channels"
)

// ChannelProviderName is the per-user key. Non-bound triggers must keep the bare
// provider (webhook/cron/rss unaffected); bound users must get distinct names.
func TestChannelProviderName_PerUser(t *testing.T) {
	if got := ChannelProviderName("telegram", ""); got != "telegram" {
		t.Fatalf("non-bound must stay bare, got %q", got)
	}
	a := ChannelProviderName("telegram", "userA")
	b := ChannelProviderName("telegram", "userB")
	if a == b {
		t.Fatalf("two users must differ: %q == %q", a, b)
	}
	if a == "telegram" || b == "telegram" {
		t.Fatalf("bound names must not be bare: %q %q", a, b)
	}
	if got := ChannelProviderName("telegram", "userA"); got != a {
		t.Fatalf("must be stable for same user: %q != %q", got, a)
	}
}

// The core multi-tenancy guarantee: two users arming the SAME app+provider get
// two distinct triggers AND two distinct routes, so each user's poll event (which
// carries the per-user provider name) lands on that user's own trigger — never
// collapsed onto a single shared route as it was before the fix.
func TestManager_ChannelRouteIsolatedPerUser(t *testing.T) {
	st := newStore(t)
	reg := adapter.NewRegistry()
	mgr := NewManager(st, reg)
	ctx := context.Background()

	arm := func(user string) string {
		id, err := mgr.Arm(ctx, TriggerSpec{
			AppID: "claw", Provider: "telegram", Adapter: "telegram",
			BoundUserID: user, DefaultAgent: "claw",
			Activation: channels.ActivationConfig{Session: channels.SessionShared},
		})
		if err != nil {
			t.Fatalf("arm %s: %v", user, err)
		}
		return id
	}
	idA := arm("userA")
	idB := arm("userB")
	if idA == idB {
		t.Fatalf("per-user triggers must be distinct, both = %s", idA)
	}

	// Each user's adapter emits with its per-user provider name.
	fire := func(user, dedup string) {
		ev := adapter.Event{
			AppID: "claw", Adapter: "telegram",
			Provider: ChannelProviderName("telegram", user),
			Source:   "chat1", Message: "hi", DedupKey: dedup,
		}
		if err := mgr.Sink()(ctx, ev); err != nil {
			t.Fatalf("sink %s: %v", user, err)
		}
	}
	fire("userA", "a1")
	fire("userB", "b1")

	jobs, err := st.Claim(ctx, 10, 30*time.Second)
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if len(jobs) != 2 {
		t.Fatalf("expected 2 routed jobs (one per user), got %d", len(jobs))
	}
	byTrigger := map[string]bool{}
	for _, j := range jobs {
		if j.AppID != "claw" {
			t.Fatalf("wrong app: %+v", j)
		}
		byTrigger[j.TriggerID] = true
	}
	if len(byTrigger) != 2 {
		t.Fatalf("two users' events must route to two distinct triggers, got %d: %v", len(byTrigger), byTrigger)
	}
	if !byTrigger[idA] || !byTrigger[idB] {
		t.Fatalf("events did not route to the expected per-user triggers: %v (want %s,%s)", byTrigger, idA, idB)
	}
}

// Locks the perUserChannelAdapter contract: telegram/discord/connector route per-user
// (two users → two distinct route keys); cron/rss (app-level) share one route key.
func TestRouteKey_PerUserContract(t *testing.T) {
	key := func(adapter, user string) string {
		return routeKeyFromSpec(TriggerSpec{AppID: "app", Provider: "p", Adapter: adapter, BoundUserID: user})
	}
	for _, ad := range []string{"telegram", "discord", "connector", "cron", "rss"} {
		if key(ad, "userA") == key(ad, "userB") {
			t.Fatalf("%s must route per-user (distinct keys), got same", ad)
		}
		if key(ad, "userA") == key(ad, "") {
			t.Fatalf("%s bound key must differ from bare key", ad)
		}
	}
	// whatsapp is deliberately left bare (shared) until it gets per-user paths.
	for _, ad := range []string{"whatsapp"} {
		if key(ad, "userA") != key(ad, "userB") {
			t.Fatalf("%s must still share ONE route key (bare) until per-user paths land", ad)
		}
	}
}
