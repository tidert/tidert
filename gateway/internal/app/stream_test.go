package app

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestStream_TheTextArrivesWholeAndInOrder(t *testing.T) {
	up := newUpstream(t)
	g := newGateway(t, nil)
	g.route(up, "m1", "up-model")
	up.reply = sse(textChunk("chatcmpl-1", "Hel"), textChunk("chatcmpl-1", "lo "), textChunk("chatcmpl-1", "wörld 漢"), finishChunk("chatcmpl-1", 7, 3))

	code, events := g.stream(chatOf("hi"))
	if code != 200 {
		t.Fatalf("status %d", code)
	}
	if events[len(events)-1] != "[DONE]" {
		t.Fatalf("the stream ends with [DONE]: %v", events)
	}
	var text strings.Builder
	for _, e := range events[:len(events)-1] {
		var c struct {
			Choices []struct {
				Delta struct {
					Content *string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(e), &c); err != nil {
			t.Fatalf("not JSON: %s", e)
		}
		for _, ch := range c.Choices {
			if ch.Delta.Content != nil {
				text.WriteString(*ch.Delta.Content)
			}
		}
	}
	if text.String() != "Hello wörld 漢" {
		t.Fatalf("text %q", text.String())
	}
	if got := up.last()["model"]; got != "up-model" {
		t.Fatalf("the provider gets its own model name, got %v", got)
	}
}

func TestStream_EveryChunkOfOneAnswerHasTheSameID(t *testing.T) {
	for _, upstreamID := range []string{"msg_01XYZ", ""} {
		up := newUpstream(t)
		g := newGateway(t, nil)
		g.route(up, "m1", "up-model")
		up.reply = sse(textChunk(upstreamID, "a"), textChunk(upstreamID, "b"), textChunk(upstreamID, "c"), finishChunk(upstreamID, 5, 3))

		_, events := g.stream(chatOf("hi"))
		ids := map[string]bool{}
		for _, e := range events {
			if e == "[DONE]" {
				continue
			}
			var c struct {
				ID string `json:"id"`
			}
			_ = json.Unmarshal([]byte(e), &c)
			if !strings.HasPrefix(c.ID, "chatcmpl-") {
				t.Fatalf("upstream id %q: chunk id %q is not an OpenAI chat id", upstreamID, c.ID)
			}
			ids[c.ID] = true
		}
		if len(ids) != 1 {
			t.Fatalf("upstream id %q: one answer carried %d ids: %v", upstreamID, len(ids), ids)
		}
	}
}
