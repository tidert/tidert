package tokencount

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/tiktoken-go/tokenizer"
)

type Counter struct {
	cache   *countCache
	localHF *LocalHF
}

func New() *Counter {
	return &Counter{
		cache:   newCountCache(defaultCacheMaxEntries),
		localHF: NewLocalHF(defaultTokenizerCacheDir()),
	}
}

func defaultTokenizerCacheDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".fluxrt", "tools", "tokenizers")
}

func (c *Counter) Count(text, provider, model string) (int, error) {
	if text == "" {
		return 0, nil
	}
	if enc, exact := encodingFor(model); exact {
		famKey := string(enc)
		if n, hit := c.cache.get(famKey, text); hit {
			return n, nil
		}
		if n, ok := OfflineExactCount(text, model); ok {
			c.cache.put(famKey, text, n)
			return n, nil
		}
	}
	// Embedded tiktoken-vocab families (e.g. Kimi): pure-Go, exact, no CGO —
	// tried before the HF (daulet) path since these models ship a tiktoken vocab,
	// not a tokenizer.json.
	if ct, ok := customFamilyFor(model); ok {
		famKey := "tt:" + model
		if n, hit := c.cache.get(famKey, text); hit {
			return n, nil
		}
		n, err := ct.Count(text)
		if err != nil {
			return 0, fmt.Errorf("tokencount: no exact tokenizer for model %q: %w", model, err)
		}
		c.cache.put(famKey, text, n)
		return n, nil
	}

	// Embedded HuggingFace tokenizer.json families (deepseek/glm/qwen/mimo):
	// exact, self-contained (no HF download), no gateway dependency. Present only
	// in localtok builds; nil otherwise (falls through to the download path).
	if countEmbeddedHF != nil {
		if n, ok, err := countEmbeddedHF(model, text, c.cache); ok {
			if err != nil {
				return 0, fmt.Errorf("tokencount: no exact tokenizer for model %q: %w", model, err)
			}
			return n, nil
		}
	}

	famKey := "hf:" + model
	if n, hit := c.cache.get(famKey, text); hit {
		return n, nil
	}
	n, err := c.localHF.Count(text, model)
	if err != nil {
		return 0, fmt.Errorf("tokencount: no exact tokenizer for model %q: %w", model, err)
	}
	c.cache.put(famKey, text, n)
	return n, nil
}

func (c *Counter) CountConversation(model string, messages []ChatMessage, toolSchemas []string) (int, bool) {
	return c.localHF.CountConversation(model, messages, toolSchemas)
}

var codecCache sync.Map

func codecFor(enc tokenizer.Encoding) (tokenizer.Codec, bool) {
	if v, ok := codecCache.Load(enc); ok {
		return v.(tokenizer.Codec), true
	}
	built, err := tokenizer.Get(enc)
	if err != nil {
		return nil, false
	}
	v, _ := codecCache.LoadOrStore(enc, built)
	return v.(tokenizer.Codec), true
}

// offlineCache backs the standalone OfflineExactCount, which (unlike *Counter)
// has no cache of its own to borrow — countEmbeddedHF requires a non-nil one.
var offlineCache = newCountCache(defaultCacheMaxEntries)

// OfflineExactCount counts tokens for `model` using ONLY self-contained,
// no-network tokenizers, mirroring the offline families of *Counter.Count:
// OpenAI tiktoken, the embedded tiktoken-vocab families (Kimi), and — in localtok
// builds — the embedded HuggingFace families (deepseek/glm/qwen/mimo). It returns
// ok=false only when none of these covers the model.
//
// It previously tried OpenAI alone, so EVERY non-OpenAI model reported "inexact".
// The tool-injection planner treats an inexact count as a hard signal to fall
// back to discovery mode (search_tools/execute_tool) — so kimi/deepseek/glm/qwen
// agents were forced into discovery even with a handful of tools, making them
// flail on tool lookup instead of just calling their tools directly.
func OfflineExactCount(text, model string) (int, bool) {
	if text == "" {
		return 0, true
	}
	// OpenAI tiktoken families.
	if enc, ok := encodingFor(model); ok {
		if codec, ok := codecFor(enc); ok {
			if n, err := codec.Count(text); err == nil {
				return n, true
			}
		}
	}
	// Embedded tiktoken-vocab families (e.g. Kimi): pure-Go, exact, no CGO.
	if ct, ok := customFamilyFor(model); ok {
		if n, err := ct.Count(text); err == nil {
			return n, true
		}
	}
	// Embedded HuggingFace tokenizer.json families — present only in localtok
	// builds (nil otherwise, so this is skipped without one).
	if countEmbeddedHF != nil {
		if n, ok, err := countEmbeddedHF(model, text, offlineCache); ok && err == nil {
			return n, true
		}
	}
	return 0, false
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
