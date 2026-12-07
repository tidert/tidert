//go:build localtok

package tokencount

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/daulet/tokenizers"
	"golang.org/x/sync/singleflight"
)

const localHFFailureTTL = 10 * time.Minute

type LocalHF struct {
	mu       sync.Mutex
	cache    map[string]*tokenizers.Tokenizer
	failures map[string]failedLookup
	dir      string
	sf       singleflight.Group
	tmpl     *chatTemplateCache
}

type failedLookup struct {
	at  time.Time
	err error
}

func NewLocalHF(cacheDir string) *LocalHF {
	return &LocalHF{
		cache:    make(map[string]*tokenizers.Tokenizer),
		failures: make(map[string]failedLookup),
		dir:      cacheDir,
		tmpl:     newChatTemplateCache(cacheDir),
	}
}

func (l *LocalHF) Count(text, model string) (int, error) {
	tok, err := l.get(model)
	if err != nil {
		return 0, err
	}
	ids, _, err := tok.EncodeErr(text, false)
	if err != nil {
		return 0, fmt.Errorf("tokencount: encode with %q: %w", model, err)
	}
	return len(ids), nil
}

func (l *LocalHF) CountConversation(model string, messages []ChatMessage, toolSchemas []string) (int, bool) {
	tok, err := l.get(model)
	if err != nil {
		return 0, false
	}
	tmplStr, ok := l.tmpl.templateFor(model)
	if !ok {
		return 0, false
	}
	rendered, err := renderChatTemplate(tmplStr, messages, toolSchemas)
	if err != nil {
		return 0, false
	}
	ids, _, err := tok.EncodeErr(rendered, false)
	if err != nil {
		return 0, false
	}
	return len(ids), true
}

// normalizeHFRepo turns a gateway/router model id into a plain HuggingFace
// "owner/repo". Cloudflare Workers-AI ids arrive as "@cf/moonshotai/kimi-…";
// the leading "@<provider>/" segment is a routing prefix, not part of the HF
// repo, so strip a leading "@…/" so FromPretrained can resolve the real repo.
func normalizeHFRepo(model string) string {
	m := strings.TrimSpace(model)
	if strings.HasPrefix(m, "@") {
		if i := strings.IndexByte(m, '/'); i >= 0 {
			m = m[i+1:]
		}
	}
	return m
}

func (l *LocalHF) get(model string) (*tokenizers.Tokenizer, error) {
	l.mu.Lock()
	if t, ok := l.cache[model]; ok {
		l.mu.Unlock()
		return t, nil
	}
	if f, ok := l.failures[model]; ok && time.Since(f.at) < localHFFailureTTL {
		l.mu.Unlock()
		return nil, f.err
	}
	l.mu.Unlock()

	v, err, _ := l.sf.Do(model, func() (any, error) {
		l.mu.Lock()
		if t, ok := l.cache[model]; ok {
			l.mu.Unlock()
			return t, nil
		}
		l.mu.Unlock()

		t, err := tokenizers.FromPretrained(normalizeHFRepo(model), tokenizers.WithCacheDir(l.dir))

		l.mu.Lock()
		defer l.mu.Unlock()
		if err != nil {
			wrapped := fmt.Errorf("no tokenizer.json for %q: %w", model, err)
			l.failures[model] = failedLookup{at: time.Now(), err: wrapped}
			return nil, wrapped
		}
		l.cache[model] = t
		delete(l.failures, model)
		return t, nil
	})
	if err != nil {
		return nil, err
	}
	return v.(*tokenizers.Tokenizer), nil
}
