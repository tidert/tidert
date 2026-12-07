package truncation

import (
	"hash/maphash"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/tiktoken-go/tokenizer"

	"github.com/fluxrt/fluxrt/gateway/internal/safego"
)

const messageCountCacheMax = 1 << 18

type messageCountKey struct {
	enc  tokenizer.Encoding
	a, b uint64
}

var (
	messageCountSeedA = maphash.MakeSeed()
	messageCountSeedB = maphash.MakeSeed()
	messageCounts     sync.Map
	messageCountSize  atomic.Int64
	messageEvicting   atomic.Bool
)

var tiktokenCodecs sync.Map

func init() {
	tiktokenCodecFor(tokenizer.O200kBase)
	tiktokenCodecFor(tokenizer.Cl100kBase)
}

func tiktokenCodecFor(enc tokenizer.Encoding) (tokenizer.Codec, bool) {
	if v, ok := tiktokenCodecs.Load(enc); ok {
		return v.(tokenizer.Codec), true
	}
	built, err := tokenizer.Get(enc)
	if err != nil {
		return nil, false
	}
	v, _ := tiktokenCodecs.LoadOrStore(enc, built)
	return v.(tokenizer.Codec), true
}

func encodingFor(model string) (tokenizer.Encoding, bool) {
	m := strings.ToLower(strings.TrimSpace(model))
	if i := strings.LastIndex(m, "/"); i >= 0 {
		m = m[i+1:]
	}
	switch {
	case hasAnyPrefix(m, "gpt-4o", "chatgpt-4o", "gpt-4.1", "gpt-5", "o1", "o3", "o4"):
		return tokenizer.O200kBase, true
	case hasAnyPrefix(m, "gpt-4", "gpt-3.5", "gpt-35"):
		return tokenizer.Cl100kBase, true
	}
	return "", false
}

func hasAnyPrefix(s string, prefixes ...string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func messageText(m Message) string {
	var b strings.Builder
	if m.Content != "" {
		b.WriteString(m.Content)
	}
	for _, p := range m.Parts {
		if p.Type == "text" {
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

func ExactCount(model string, msgs []Message) (int, bool) {
	enc, ok := encodingFor(model)
	if !ok {
		return 0, false
	}
	codec, ok := tiktokenCodecFor(enc)
	if !ok {
		return 0, false
	}
	total := 0
	for _, m := range msgs {
		n, ok := messageTokens(enc, codec, m)
		if !ok {
			return 0, false
		}
		total += n + 4
	}
	return total, true
}

func messageTokens(enc tokenizer.Encoding, codec tokenizer.Codec, m Message) (int, bool) {
	key := messageKey(enc, m)
	if v, ok := messageCounts.Load(key); ok {
		return v.(int), true
	}
	n := 0
	if txt := messageText(m); txt != "" {
		c, err := codec.Count(txt)
		if err != nil {
			return 0, false
		}
		n = c
	}
	if _, loaded := messageCounts.LoadOrStore(key, n); !loaded {
		if messageCountSize.Add(1) > messageCountCacheMax && messageEvicting.CompareAndSwap(false, true) {
			safego.Go("truncation.evictMessageCounts", evictMessageCounts)
		}
	}
	return n, true
}

func messageKey(enc tokenizer.Encoding, m Message) messageCountKey {
	var ha, hb maphash.Hash
	ha.SetSeed(messageCountSeedA)
	hb.SetSeed(messageCountSeedB)
	write := func(s string) {
		ha.WriteString(s)
		hb.WriteString(s)
		ha.WriteByte(0)
		hb.WriteByte(0)
	}
	write(m.Content)
	for _, p := range m.Parts {
		if p.Type == "text" {
			write(p.Text)
		}
	}
	return messageCountKey{enc: enc, a: ha.Sum64(), b: hb.Sum64()}
}

func evictMessageCounts() {
	defer messageEvicting.Store(false)
	i := 0
	messageCounts.Range(func(k, _ any) bool {
		if i%2 == 0 {
			messageCounts.Delete(k)
			messageCountSize.Add(-1)
		}
		i++
		return true
	})
}

// TextTokens counts the tokens of text with the model's tokenizer when it is
// known, and estimates four characters per token otherwise.
func TextTokens(model, text string) int {
	if text == "" {
		return 0
	}
	if enc, ok := encodingFor(model); ok {
		if codec, ok := tiktokenCodecFor(enc); ok {
			if n, err := codec.Count(text); err == nil {
				return n
			}
		}
	}
	return (len(text) + 3) / 4
}
