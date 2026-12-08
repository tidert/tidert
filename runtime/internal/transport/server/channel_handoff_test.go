package server

import (
	"context"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

func TestPassHandoff_ReadsWhoTakesOver(t *testing.T) {
	cases := map[string][2]string{
		"@jade c'est de la compta":  {"jade", "c'est de la compta"},
		"@Jade: invoices are hers":  {"jade", "invoices are hers"},
		"@jade":                     {"jade", ""},
		"not mine, design question": {"", "not mine, design question"},
		"@all everyone got it":      {"", "@all everyone got it"},
	}
	for in, want := range cases {
		if target, why := passHandoff(in); target != want[0] || why != want[1] {
			t.Errorf("passHandoff(%q) = %q, %q; want %q, %q", in, target, why, want[0], want[1])
		}
	}
}

func TestLastMessageRef_PointsAtTheOriginalMessage(t *testing.T) {
	if got := lastMessageRef("> quoted [m:3]\n@ada: can you check the invoice? [m:12]"); got != "[m:12]" {
		t.Fatalf("got %q", got)
	}
	if lastMessageRef("no reference") != "" {
		t.Fatal("no reference means nothing to compare")
	}
}

func TestHandoffRecipient_OnlyATeammate(t *testing.T) {
	ch := &schema.ChannelBlock{Members: []schema.ChannelMember{{Handle: "nina", AppID: "a"}, {Handle: "jade", AppID: "b"}}}
	if got := handoffRecipient(ch, "jade", "nina"); got != "jade" {
		t.Fatalf("got %q", got)
	}
	if got := handoffRecipient(ch, "nina", "nina"); got != "" {
		t.Fatal("an agent cannot hand a message to itself")
	}
	if got := handoffRecipient(ch, "bob", "nina"); got != "" {
		t.Fatal("only a member of the channel can take over")
	}
}

func appendUser(t *testing.T, d *Daemon, sid, text string) {
	t.Helper()
	if _, err := d.sessionStore.AppendDurable(context.Background(), sessionstore.Event{
		Type: sessionstore.EventUserMessage, SessionID: sid, AppID: "fluxrt-code", UserID: "alice",
		Message: &sessionstore.MessagePayload{Role: "user", Content: text},
	}); err != nil {
		t.Fatal(err)
	}
}

func TestHandoff_KnowsWhatWasReceivedAndWhoAlreadyHasIt(t *testing.T) {
	d := newChannelConnectorDaemon(t, nil)
	mkSession(t, d, "jade-sess", "alice", "fluxrt-code")
	if err := d.gdb.Create(&models.ChannelMemberSession{
		ChannelSession: "chan-sess", Handle: "jade", Principal: "alice", MemberApp: "fluxrt-code", MemberSession: "jade-sess", CreatedAt: time.Now().UTC(),
	}).Error; err != nil {
		t.Fatal(err)
	}
	appendUser(t, d, "member-sess", "@ada: can you check the March invoice? [m:12]")
	appendUser(t, d, "jade-sess", "@ada: hello everyone [m:9]")
	var got string
	for i := 0; i < 200 && got == ""; i++ {
		got = d.memberLastReceived("member-sess", 0)
		time.Sleep(5 * time.Millisecond)
	}
	if got != "@ada: can you check the March invoice? [m:12]" {
		t.Fatalf("the question the member received, got %q", got)
	}
	ctx := context.Background()
	if d.memberAlreadyReceived(ctx, "chan-sess", "jade", "[m:12]") {
		t.Fatal("jade never received [m:12], so it must be forwarded")
	}
	if !d.memberAlreadyReceived(ctx, "chan-sess", "jade", "[m:9]") {
		t.Fatal("a message sent to everyone is not forwarded twice")
	}
}
