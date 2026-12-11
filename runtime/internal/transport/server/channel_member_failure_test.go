package server

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

func channelWithMember(t *testing.T) (*Daemon, func() []sessionstore.Event) {
	t.Helper()
	d := newAgentMsgTestDaemon(t)
	if err := d.gdb.AutoMigrate(&models.ChannelMemberSession{}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.sessionStore.AppendDurable(context.Background(), sessionstore.Event{
		Type: sessionstore.EventSessionStarted, SessionID: "chan-1", AppID: "channel-compta", UserID: "alice",
		Meta: &sessionstore.MetaPayload{Title: "#compta"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := d.gdb.Create(&models.ChannelMemberSession{
		ChannelSession: "chan-1", Handle: "maya", Principal: "alice",
		MemberApp: "analyst", MemberSession: "member-1", CreatedAt: time.Now().UTC(),
	}).Error; err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []sessionstore.Event
	sub, err := d.sessionStore.Subscribe("chan-1", func(ev sessionstore.Event) {
		mu.Lock()
		got = append(got, ev)
		mu.Unlock()
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sub.Cancel)
	return d, func() []sessionstore.Event {
		mu.Lock()
		defer mu.Unlock()
		return append([]sessionstore.Event(nil), got...)
	}
}

func channelErrors(events []sessionstore.Event) []*sessionstore.ErrorPayload {
	var out []*sessionstore.ErrorPayload
	for _, ev := range events {
		if ev.Type == sessionstore.EventError && ev.Error != nil {
			out = append(out, ev.Error)
		}
	}
	return out
}

func TestChannel_MemberQuotaFailureReachesTheChannel(t *testing.T) {
	d, events := channelWithMember(t)

	d.channelRelayMemberFailure(context.Background(), "member-1", errors.New("gateway 402: insufficient_quota, you exceeded your current quota"))

	var errs []*sessionstore.ErrorPayload
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if errs = channelErrors(events()); len(errs) > 0 {
			break
		}
	}
	if len(errs) != 1 {
		t.Fatalf("the channel must show exactly one error, got %d", len(errs))
	}
	e := errs[0]
	if e.Category != "billing" || e.Code != "insufficient_balance" {
		t.Fatalf("a quota failure must be classified like in the normal chat, got category=%q code=%q", e.Category, e.Code)
	}
	if e.Retry == nil || *e.Retry {
		t.Fatal("retrying from the channel cannot rerun the member, so no retry is offered")
	}
	if e.Context["handle"] != "maya" {
		t.Fatalf("the error must say which agent failed, got %v", e.Context)
	}
}

func TestChannel_StoppedOrUnknownMemberStaysSilent(t *testing.T) {
	d, events := channelWithMember(t)

	d.channelRelayMemberFailure(context.Background(), "member-1", context.Canceled)
	d.channelRelayMemberFailure(context.Background(), "not-a-member", errors.New("boom"))
	d.channelRelayMemberFailure(context.Background(), "member-1", nil)
	time.Sleep(200 * time.Millisecond)

	if errs := channelErrors(events()); len(errs) != 0 {
		t.Fatalf("a stop by the user, a non-member session or a clean turn must post nothing, got %d errors", len(errs))
	}
}

func TestChannel_AMemberThatCannotBeReachedIsNamedInTheChannel(t *testing.T) {
	d, events := channelWithMember(t)

	d.channelMemberUnreachable("chan-1", "channel-compta", "alice", "jade", errors.New("member app \"x\" is not available in this workspace"))

	var errs []*sessionstore.ErrorPayload
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if errs = channelErrors(events()); len(errs) > 0 {
			break
		}
	}
	if len(errs) != 1 || errs[0].Code != "member_unavailable" || errs[0].Detail != "jade" || *errs[0].Retry {
		t.Fatalf("the channel must say which agent was not reached, got %+v", errs)
	}
}

func TestChannelEntry_FallsBackWhenTheLeadLeft(t *testing.T) {
	ch := &schema.ChannelBlock{Entry: "old", Members: []schema.ChannelMember{{Handle: "nina"}, {Handle: "jade"}}}
	if got := channelEntry(ch); got != "nina" {
		t.Fatalf("a lead that left the channel falls back to the first member, got %q", got)
	}
	if got := channelRecipients(ch, "bonjour", "", true); len(got) != 1 || got[0] != "nina" {
		t.Fatalf("a message naming nobody must still reach someone, got %v", got)
	}
	ch.Entry = "jade"
	if got := channelEntry(ch); got != "jade" {
		t.Fatalf("a lead still in the channel stays the lead, got %q", got)
	}
}
