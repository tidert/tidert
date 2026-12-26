package channelhost

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tidert/tidert/runtime/pkg/channel"
)

func (w *world) postAll(t *testing.T, fields map[string]any) {
	t.Helper()
	body, _ := json.Marshal(fields)
	r := httptest.NewRequest(http.MethodPost, "/channels/support", strings.NewReader(string(body)))
	r.Header.Set("X-Echo-Secret", "s")
	rec := httptest.NewRecorder()
	if w.host.ServeWebhook(rec, r, "support", ""); rec.Code != http.StatusOK {
		t.Fatalf("the platform was answered %d", rec.Code)
	}
}

// The echo platform gives every message sent the id "m".
func TestTheAgentKnowsWhichMessageIsAnswered(t *testing.T) {
	t.Parallel()
	w := newAnsweredWorld(t)
	for i, c := range []struct{ to, want string }{
		{"m", "[They reply to your message: \"answer of room-1\"]\nyes, that one"},
		{"e0", "[They reply to their own message: \"hello\"]\nyes, that one"},
		{"long-gone", "[They reply to an earlier message, whose words are not available]\nyes, that one"},
		{"", "yes, that one"},
	} {
		w.postAll(t, map[string]any{"id": "q" + string(rune('0'+i)), "from": "sam", "text": "yes, that one", "reply_to": c.to})
		w.hears(t, "answer of room-1")
		if got := w.rooms.heard(); got[len(got)-1] != "room-1: "+c.want {
			t.Errorf("a reply to %q: the agent read %q", c.to, got[len(got)-1])
		}
	}
}

func TestSomeoneElsesMessageIsNotQuoted(t *testing.T) {
	t.Parallel()
	w := newAnsweredWorld(t)
	w.postAll(t, map[string]any{"id": "q1", "from": "eve", "text": "this one", "reply_to": "e0"})
	w.receive(t)
	if got := w.rooms.heard(); strings.Contains(got[len(got)-1], "hello") {
		t.Fatalf("eve was given the words of sam: %q", got[len(got)-1])
	}
}

// Many people answer a question by replying to it: the words alone decide.
func TestAReplyToAQuestionStillDecides(t *testing.T) {
	t.Parallel()
	quoted := func(text string) channel.Part {
		return channel.Part{Type: channel.PartText, Text: text, Quote: &channel.Quote{Text: "Which day?", From: channel.AuthorAccount}}
	}
	parts := []channel.Part{{Type: channel.PartText, Text: "well"}, quoted("2"), {Type: channel.PartText, Text: "please"}, quoted("yes")}
	text, said, _, err := (&Host{}).read(t.Context(), InstanceSpec{}, nil, 0, Person{}, channel.Event{Parts: parts})
	if want := "[They reply to your message: \"Which day?\"]\n"; err != nil || text != "well\n"+want+"2\nplease\n"+want+"yes" || said != "well\n2\nplease\nyes" {
		t.Fatalf("%q, %q, %v", text, said, err)
	}
	_, said, _, _ = (&Host{}).read(t.Context(), InstanceSpec{}, nil, 0, Person{}, channel.Event{Parts: parts[1:2]})
	open := openAsk{Ask: Ask{Options: []Option{{Label: "Monday"}, {Label: "Tuesday", Decision: Decision{Approve: true}}}}}
	if d := open.typed(said); d == nil || !d.Approve {
		t.Fatalf("the reply %q decides %+v", said, d)
	}
}

// newAnsweredWorld has a first answer, sent and recorded: the echo platform hands it over just before the host records its id.
func newAnsweredWorld(t *testing.T) apartWorld {
	t.Helper()
	w := newApartWorld(t)
	until(t, "the first answer was not recorded", func() bool {
		it, err := w.host.queue.Message(t.Context(), "support", "sam", "m")
		return err == nil && it != nil
	})
	return w
}

func TestAReactionWaitsForTheNextMessage(t *testing.T) {
	t.Parallel()
	w := newAnsweredWorld(t)
	w.postAll(t, map[string]any{"id": "r1", "from": "sam", "reaction": channel.Reaction{MessageID: "m", Emoji: "👍"}})
	until(t, "the reaction was not kept", func() bool { return strings.Contains(w.told(t), "👍") })
	w.silent(t)
	if got := w.rooms.heard(); len(got) != 1 {
		t.Fatalf("a reaction started a turn: %q", got)
	}
	w.postAll(t, map[string]any{"id": "r2", "from": "sam", "reaction": channel.Reaction{MessageID: "m"}})
	until(t, "the end of the reaction was not kept", func() bool { return strings.Contains(w.told(t), "took back") })
	w.post(t, "s", "e1", "sam", "book it")
	w.hears(t, "answer of room-1")
	want := "room-1: [Since you last read this chat]\n" +
		"The person reacted 👍 to your message: \"answer of room-1\"\n" +
		"The person took back their reaction to your message: \"answer of room-1\"\n" +
		"[Their message]\nbook it"
	if got := w.rooms.heard(); got[len(got)-1] != want {
		t.Fatalf("the agent read\n%s\nwant\n%s", got[len(got)-1], want)
	}
	if told := w.told(t); told != "" {
		t.Fatalf("still to read: %s", told)
	}
}

func TestAReactionIsToldToAnAppThatAsksForIt(t *testing.T) {
	t.Parallel()
	for _, asks := range []bool{true, false} {
		heard := make(chan map[string]any, 16)
		app := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			var e map[string]any
			_ = json.Unmarshal(raw, &e)
			heard <- e
		}))
		w := newAnsweredWorld(t)
		sink := EventSink{URL: app.URL, Secret: "s"}
		if asks {
			sink.Types = []string{"message.reaction"}
		}
		w.host.mu.Lock()
		spec := w.host.instances["support"]
		w.host.setInstance("support", nil)
		spec.Events = sink
		w.host.setInstance("support", &spec)
		w.host.mu.Unlock()
		w.postAll(t, map[string]any{"id": "r1", "from": "sam", "reaction": channel.Reaction{MessageID: "m", Emoji: "👍"}})
		if !asks {
			until(t, "the reaction was not kept", func() bool { return strings.Contains(w.told(t), "👍") })
			w.post(t, "s", "e1", "sam", "hi")
		}
		for {
			e := <-heard
			if !asks && e["type"] == "message.reaction" {
				t.Errorf("an app that did not ask for reactions heard %v", e)
			}
			if !asks && e["type"] != "message.received" {
				continue // the end of the first answer
			}
			if asks {
				reaction := e["message"].(map[string]any)["reaction"].(map[string]any)
				to := reaction["to"].(map[string]any)
				if e["type"] != "message.reaction" || reaction["emoji"] != "👍" || to["text"] != "answer of room-1" || to["from"] != "account" {
					t.Errorf("the app heard %v", e)
				}
			}
			break
		}
		app.Close()
	}
}
