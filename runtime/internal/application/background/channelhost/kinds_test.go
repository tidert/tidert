package channelhost

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/tidert/tidert/runtime/pkg/channel"
)

func everyKind() Tell {
	return Tell{Text: "here", ReplyTo: "w1", Sticker: &Attachment{Name: "ok.webp", Size: 5},
		Location: &channel.Location{Latitude: 48.85, Longitude: 2.35, Name: "Club"}, Contact: &channel.Contact{Name: "Ana", Phone: "+44"}}
}

func TestEveryKindGoesAsWhatTheChannelAnnounces(t *testing.T) {
	t.Parallel()
	files := &channel.FileCapability{MaxBytes: 10}
	full := channel.Capabilities{Files: files, Quotes: true, Sends: []channel.MessageType{channel.MessageLocation, channel.MessageContact, channel.MessageSticker, channel.MessageReaction}}
	type sent struct {
		Type    channel.MessageType
		Text    string
		ReplyTo string
	}
	const told = "here\n[Sticker] ok.webp\n[Location] Club, 48.85, 2.35\n[Contact] Ana, +44"
	for name, c := range map[string]struct {
		caps channel.Capabilities
		want []sent
	}{
		"a channel with all": {full, []sent{{"text", "here", "w1"}, {"sticker", "", ""}, {"location", "", ""}, {"contact", "", ""}}},
		// What a channel written before these kinds receives is only what it knew.
		"a channel with none": {channel.Capabilities{Files: files}, []sent{{"text", "here", ""}, {"file", "", ""}, {"text", "Club\n48.85, 2.35", ""}, {"text", "Ana\n+44", ""}}},
	} {
		outs, words, err := everyKind().outbounds(c.caps, "u")
		if err != nil || words != told || len(outs) != len(c.want) {
			t.Errorf("%s: %+v, %q, %v", name, outs, words, err)
			continue
		}
		for i, out := range outs {
			if got := (sent{out.Message.Type, out.Message.Text, out.Target.ReplyTo}); got != c.want[i] {
				t.Errorf("%s, message %d: %+v, want %+v", name, i, got, c.want[i])
			}
		}
	}
	thumb := "👍"
	outs, words, err := Tell{Reaction: &thumb, ReplyTo: "w1"}.outbounds(full, "u")
	if err != nil || len(outs) != 1 || outs[0].Message.Emoji != thumb || outs[0].Target.ReplyTo != "w1" || words != "[Reaction] 👍" {
		t.Errorf("a reaction: %+v, %q, %v", outs, words, err)
	}
	if _, _, err := (Tell{Reaction: &thumb, ReplyTo: "w1"}).outbounds(channel.Capabilities{}, "u"); !errors.Is(err, ErrReactionRefused) {
		t.Errorf("a reaction on a channel with none: %v", err)
	}
	if _, _, err := everyKind().outbounds(channel.Capabilities{}, "u"); !errors.Is(err, ErrFileRefused) {
		t.Errorf("a sticker on a channel with no file: %v", err)
	}
}

// The echo channel announces none of the new kinds.
func TestALocationReachesAChannelThatHasNone(t *testing.T) {
	t.Parallel()
	w := newApartWorld(t)
	if err := w.host.Tell(t.Context(), w.link(t), Tell{ID: "place", ReplyTo: "e0", Location: &channel.Location{Latitude: 1, Longitude: 2, Name: "Club"}}); err != nil {
		t.Fatal(err)
	}
	w.hears(t, "Club\n1, 2")
	var told []string
	if err := json.Unmarshal([]byte(w.told(t)), &told); err != nil || len(told) != 1 || told[0] != "[Location] Club, 1, 2" {
		t.Errorf("the agent will read %q, %v", told, err)
	}
}
