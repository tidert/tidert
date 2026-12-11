package server

import (
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
)

func channelDefWith(handles ...string) *schema.AppDefinition {
	def := &schema.AppDefinition{Channel: &schema.ChannelBlock{}}
	for _, h := range handles {
		def.Channel.Members = append(def.Channel.Members, schema.ChannelMember{Handle: h, AppID: "chat"})
	}
	return def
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
