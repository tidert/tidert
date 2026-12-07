package truncation

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

var benchWords = strings.Fields("the agent reads the contract and checks every clause before it answers with a short summary of risks dates amounts parties obligations penalties termination renewal jurisdiction")

func agentConversation(turns, wordsPerTurn int, seed int64) []Message {
	r := rand.New(rand.NewSource(seed))
	msgs := []Message{{Role: "system", Content: "You are a careful agent."}}
	for t := 0; t < turns; t++ {
		var b strings.Builder
		for i := 0; i < wordsPerTurn; i++ {
			b.WriteString(benchWords[r.Intn(len(benchWords))])
			b.WriteByte(' ')
			if i%17 == 0 {
				fmt.Fprintf(&b, "%d ", r.Intn(100000))
			}
		}
		role := "user"
		if t%2 == 1 {
			role = "assistant"
		}
		msgs = append(msgs, Message{Role: role, Content: b.String()})
	}
	return msgs
}

func BenchmarkCountTokensNewTurn(b *testing.B) {
	base := agentConversation(200, 400, 1)
	if _, ok := CountTokens("gpt-4o", base); !ok {
		b.Fatal("no count")
	}
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		i++
		msgs := append(append([]Message(nil), base...), Message{Role: "user", Content: fmt.Sprintf("turn %d", i)})
		if _, ok := CountTokens("gpt-4o", msgs); !ok {
			b.Fatal("no count")
		}
	}
}

func TestCountTokens_EqualsCountingEveryMessageFromScratch(t *testing.T) {
	codec, _ := tiktokenCodecFor("o200k_base")
	msgs := agentConversation(30, 120, 7)
	msgs = append(msgs, Message{Role: "user", Parts: []ContentPart{{Type: "text", Text: "look at this"}, {Type: "image_url"}}})
	want := 0
	for _, m := range msgs {
		n, _ := codec.Count(messageText(m))
		want += n + 4
	}
	for round := 0; round < 2; round++ {
		got, ok := CountTokens("gpt-4o", msgs)
		if !ok || got != want {
			t.Fatalf("round %d: got %d want %d", round, got, want)
		}
	}
	grown := append(append([]Message(nil), msgs...), Message{Role: "assistant", Content: "a new answer with several more words"})
	n, _ := codec.Count("a new answer with several more words")
	if got, _ := CountTokens("gpt-4o", grown); got != want+n+4 {
		t.Fatalf("a new turn adds only its own tokens: got %d want %d", got, want+n+4)
	}
	edited := append([]Message(nil), msgs...)
	edited[1] = Message{Role: edited[1].Role, Content: "short"}
	before, _ := codec.Count(messageText(msgs[1]))
	after, _ := codec.Count("short")
	if got, _ := CountTokens("gpt-4o", edited); got != want-before+after {
		t.Fatalf("an edited message is counted again: got %d want %d", got, want-before+after)
	}
	if _, ok := CountTokens("some-unknown-model", msgs); ok {
		t.Fatal("a model without a known tokenizer is not counted")
	}
}
