package server

import (
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/sessionstore"
)

func channelDefWith(handles ...string) *schema.AppDefinition {
	def := &schema.AppDefinition{Channel: &schema.ChannelBlock{}}
	for _, h := range handles {
		def.Channel.Members = append(def.Channel.Members, schema.ChannelMember{Handle: h, AppID: "chat"})
	}
	return def
}

func TestMembershipDiff_SaysWhoJoinedAndWhoLeft(t *testing.T) {
	added, removed := membershipDiff([]string{"chat", "nina"}, []string{"chat", "adam"})
	if len(added) != 1 || added[0] != "adam" || len(removed) != 1 || removed[0] != "nina" {
		t.Fatalf("added=%v removed=%v", added, removed)
	}
	if a, r := membershipDiff([]string{"chat"}, []string{"chat"}); len(a)+len(r) != 0 {
		t.Fatal("an unchanged roster announces nothing")
	}
}

func channelSystemLines(t *testing.T, d *Daemon, sid string) []sessionstore.Event {
	t.Helper()
	res, err := sessionstore.ReadJSONL(d.sessionPaths.EventsFile(sid), sessionstore.JSONLBestEffort, "")
	if err != nil {
		t.Fatal(err)
	}
	var out []sessionstore.Event
	for _, ev := range res.Events {
		if ev.Type == sessionstore.EventSystemMessage && ev.Message != nil {
			out = append(out, ev)
		}
	}
	return out
}
