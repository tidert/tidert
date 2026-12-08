package server

import (
	"context"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

func TestChannelMemberDef_Resolves(t *testing.T) {
	def := &schema.AppDefinition{Channel: &schema.ChannelBlock{
		Members: []schema.ChannelMember{
			{Handle: "code", AppID: "fluxrt-code"},
			{Handle: "slides", AppID: "fluxrt-slides"},
		},
	}}
	if m := channelMemberDef(def, "slides"); m == nil || m.AppID != "fluxrt-slides" {
		t.Fatalf("expected slides→fluxrt-slides, got %+v", m)
	}
	if channelMemberDef(def, "ghost") != nil {
		t.Fatal("unknown handle must resolve to nil")
	}
	if channelMemberDef(&schema.AppDefinition{}, "code") != nil {
		t.Fatal("non-channel app must resolve to nil")
	}
}

func TestChannelRecipients(t *testing.T) {
	ch := &schema.ChannelBlock{
		Entry: "craft",
		Members: []schema.ChannelMember{
			{Handle: "craft"}, {Handle: "code"}, {Handle: "slides"},
		},
	}
	eq := func(got []string, want ...string) bool {
		if len(got) != len(want) {
			return false
		}
		for i := range got {
			if got[i] != want[i] {
				return false
			}
		}
		return true
	}
	if r := channelRecipients(ch, "hey @code do X", "", true); !eq(r, "code") {
		t.Fatalf("@code → %v", r)
	}
	if r := channelRecipients(ch, "@all status?", "", true); !eq(r, "craft", "code", "slides") {
		t.Fatalf("@all → %v", r)
	}
	if r := channelRecipients(ch, "@tous status?", "", true); len(r) != 3 {
		t.Fatalf("@tous → %v", r)
	}
	if r := channelRecipients(ch, "no mention here", "", true); !eq(r, "craft") {
		t.Fatalf("human no-mention → entry, got %v", r)
	}
	if r := channelRecipients(ch, "> @code a dit bonjour\n> @all\n\n@slides tu peux voir ?", "", true); !eq(r, "slides") {
		t.Fatalf("quoted mentions → %v", r)
	}
	if r := channelRecipients(ch, "> @code a dit bonjour\n\nmerci", "", true); !eq(r, "craft") {
		t.Fatalf("quote only → %v", r)
	}
	if r := channelRecipients(ch, "no mention here", "code", false); len(r) != 0 {
		t.Fatalf("agent no-mention must not default to entry, got %v", r)
	}
	if r := channelRecipients(ch, "@all go", "code", false); !eq(r, "craft", "slides") {
		t.Fatalf("@all excludes self, got %v", r)
	}
	// @codex must not match @code (handle boundary)
	if r := channelRecipients(ch, "ping @codex", "", true); !eq(r, "craft") {
		t.Fatalf("@codex should not match @code; got %v", r)
	}
}

func TestEnsureChannelMemberSession_Idempotent(t *testing.T) {
	d := newAgentMsgTestDaemon(t)
	if err := d.gdb.AutoMigrate(&models.ChannelMemberSession{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := d.gdb.Create(&models.ChannelMemberSession{
		ChannelSession: "c1", Handle: "code", Principal: "userA",
		MemberApp: "fluxrt-code", MemberSession: "ms-1", CreatedAt: time.Now().UTC(),
	}).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	sid, err := d.ensureChannelMemberSession(context.Background(), "c1", "code")
	if err != nil || sid != "ms-1" {
		t.Fatalf("existing mapping: sid=%q err=%v, want ms-1 (no re-create)", sid, err)
	}
}
