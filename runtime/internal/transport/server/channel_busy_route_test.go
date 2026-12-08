package server

import (
	"context"
	"reflect"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

func appendStep(t *testing.T, d *Daemon, sid, role, content string, toolCalls ...string) uint64 {
	t.Helper()
	typ := sessionstore.EventUserMessage
	if role == "assistant" {
		typ = sessionstore.EventAssistantMessage
	}
	seq, err := d.sessionStore.AppendDurable(context.Background(), sessionstore.Event{
		Type: typ, SessionID: sid, AppID: "chat", UserID: "alice",
		Message: &sessionstore.MessagePayload{Role: role, Content: content, ToolCallIDs: toolCalls},
	})
	if err != nil {
		t.Fatal(err)
	}
	return seq
}

func TestChannelBusyAsk_ParsesTheFramedMessage(t *testing.T) {
	id, original, ok := channelBusyAsk(channelBusyFraming("@jade Réponds juste : OK", "m-1"))
	if !ok || id != "m-1" || original != "@jade Réponds juste : OK" {
		t.Fatalf("got %q %q %v", id, original, ok)
	}
	if _, _, ok := channelBusyAsk("@jade écris un paragraphe"); ok {
		t.Fatal("a plain message is not a busy ask")
	}
}

func TestChannelBusyAsks_ATurnStartedByTheAskAnswersIt(t *testing.T) {
	d := quoteDaemon(t)
	sid := "member-1"
	appendStep(t, d, sid, "user", "@jade écris un paragraphe")
	appendStep(t, d, sid, "assistant", "Les phares bretons…")
	appendStep(t, d, sid, "user", channelBusyFraming("@jade Réponds juste : OK", "m-1"))
	reply := appendStep(t, d, sid, "assistant", "OK")
	if got := d.channelBusyAsksAnsweredBy(sid, reply); !reflect.DeepEqual(got, []string{"m-1"}) {
		t.Fatalf("got %v, want [m-1]", got)
	}
}

func TestChannelBusyAsks_AnAskInjectedMidWorkLeavesTheFinalReplyInPlace(t *testing.T) {
	d := quoteDaemon(t)
	sid := "member-2"
	appendStep(t, d, sid, "user", "@jade écris un paragraphe")
	appendStep(t, d, sid, "assistant", "", "call-1")
	appendStep(t, d, sid, "user", channelBusyFraming("@jade Réponds juste : OK", "m-2"))
	appendStep(t, d, sid, "assistant", "", "call-2")
	reply := appendStep(t, d, sid, "assistant", "Les phares bretons…")
	if got := d.channelBusyAsksAnsweredBy(sid, reply); got != nil {
		t.Fatalf("got %v, want nil: the final reply belongs to the thread", got)
	}
}

func TestChannelBusyOriginal_RecoversTheTextForTheReminder(t *testing.T) {
	d := quoteDaemon(t)
	appendStep(t, d, "member-3", "user", channelBusyFraming("@jade Réponds juste : OK", "m-3"))
	if got := d.channelBusyOriginal("member-3", "m-3"); got != "@jade Réponds juste : OK" {
		t.Fatalf("got %q", got)
	}
}
