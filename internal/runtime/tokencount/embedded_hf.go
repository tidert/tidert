//go:build localtok

package tokencount

import (
	_ "embed"
	"fmt"
	"strings"
	"sync"

	"github.com/daulet/tokenizers"
)

// Embedded HuggingFace tokenizer.json files for the model families the gateway
// serves whose vocab is a HF fast tokenizer (not a tiktoken vocab — Kimi/OpenAI
// take the pure-Go path instead). Embedding them makes the worker fully
// self-contained: no runtime HuggingFace download, no dependency on the gateway
// supplying a repo id, exact counts on the box. Loaded lazily via daulet's
// FromBytes and cached; only ever exercised on the background recompute path.
//
// These are gated behind `localtok` (like the rest of the daulet backend); a
// build without the tag simply has no HF families and falls through.

//go:embed assets/deepseek.tokenizer.json
var deepseekTokJSON []byte

//go:embed assets/glm.tokenizer.json
var glmTokJSON []byte

//go:embed assets/qwen.tokenizer.json
var qwenTokJSON []byte

//go:embed assets/mimo.tokenizer.json
var mimoTokJSON []byte

// embeddedHFFamily maps a family to its embedded tokenizer.json + a matcher on
// the (lowercased) resolved model id.
type embeddedHFFamily struct {
	id      string
	data    []byte
	matches func(loweredModel string) bool
}

var embeddedHFFamilies = []embeddedHFFamily{
	{id: "deepseek", data: deepseekTokJSON, matches: func(m string) bool { return strings.Contains(m, "deepseek") }},
	{id: "glm", data: glmTokJSON, matches: func(m string) bool { return strings.Contains(m, "glm") }},
	{id: "qwen", data: qwenTokJSON, matches: func(m string) bool { return strings.Contains(m, "qwen") }},
	{id: "mimo", data: mimoTokJSON, matches: func(m string) bool { return strings.Contains(m, "mimo") }},
}

type embeddedHFTokenizer struct {
	fam  embeddedHFFamily
	once sync.Once
	tok  *tokenizers.Tokenizer
	err  error
}

var (
	embeddedHFMu   sync.Mutex
	embeddedHFToks = map[string]*embeddedHFTokenizer{}
)

// embeddedHFFor returns the embedded tokenizer for the model's family, or
// (nil, false) when none is embedded for it.
func embeddedHFFor(model string) (*embeddedHFTokenizer, bool) {
	m := strings.ToLower(strings.TrimSpace(model))
	for i := range embeddedHFFamilies {
		if embeddedHFFamilies[i].matches(m) {
			embeddedHFMu.Lock()
			t := embeddedHFToks[embeddedHFFamilies[i].id]
			if t == nil {
				t = &embeddedHFTokenizer{fam: embeddedHFFamilies[i]}
				embeddedHFToks[embeddedHFFamilies[i].id] = t
			}
			embeddedHFMu.Unlock()
			return t, true
		}
	}
	return nil, false
}

func (e *embeddedHFTokenizer) get() (*tokenizers.Tokenizer, error) {
	e.once.Do(func() {
		t, err := tokenizers.FromBytes(e.fam.data)
		if err != nil {
			e.err = fmt.Errorf("tokencount: load embedded %s tokenizer: %w", e.fam.id, err)
			return
		}
		e.tok = t
	})
	return e.tok, e.err
}

// Count returns the exact token count of text for this family.
func (e *embeddedHFTokenizer) Count(text string) (int, error) {
	t, err := e.get()
	if err != nil {
		return 0, err
	}
	ids, _ := t.Encode(text, false)
	return len(ids), nil
}

// Wire the router's extension point to the embedded-HF backend (localtok only).
func init() {
	countEmbeddedHF = func(model, text string, cache *countCache) (int, bool, error) {
		e, ok := embeddedHFFor(model)
		if !ok {
			return 0, false, nil
		}
		famKey := "ehf:" + e.fam.id
		if n, hit := cache.get(famKey, text); hit {
			return n, true, nil
		}
		n, err := e.Count(text)
		if err != nil {
			return 0, true, err
		}
		cache.put(famKey, text, n)
		return n, true, nil
	}
}
