package tokencount

import (
	"bufio"
	"bytes"
	_ "embed"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"sync"

	tiktoken "github.com/pkoukk/tiktoken-go"
)

// Some gateway models ship a tiktoken vocab (a `tiktoken.model` file of
// "base64(token) rank" lines) rather than a HuggingFace `tokenizer.json`, so
// daulet/tokenizers can't load them. tiktoken vocabs are pure-Go countable via
// pkoukk/tiktoken-go — no CGO, no native lib, no build tag — so these families
// count exactly on every platform, unlike the localtok path.
//
// The vocab is embedded (no runtime download); the tokenizer is built lazily on
// first use and cached. This runs only in the background recompute worker, never
// on the agent's hot path.

//go:embed assets/kimi.tiktoken.model
var kimiVocab []byte

// customFamily describes a tiktoken-vocab model family we can count exactly.
type customFamily struct {
	id      string
	vocab   []byte
	patStr  string
	matches func(loweredModel string) bool
}

// kimiPatStr is Kimi K2's split pattern, with the model's Java-style
// "&&[^\p{Han}]" class intersection rewritten as regexp2 subtraction
// "-[\p{Han}]" (verified to match the reference tiktoken output exactly).
const kimiPatStr = `[\p{Han}]+|[^\r\n\p{L}\p{N}]?[\p{Lu}\p{Lt}\p{Lm}\p{Lo}\p{M}-[\p{Han}]]*[\p{Ll}\p{Lm}\p{Lo}\p{M}-[\p{Han}]]+(?i:'s|'t|'re|'ve|'m|'ll|'d)?|[^\r\n\p{L}\p{N}]?[\p{Lu}\p{Lt}\p{Lm}\p{Lo}\p{M}-[\p{Han}]]+[\p{Ll}\p{Lm}\p{Lo}\p{M}-[\p{Han}]]*(?i:'s|'t|'re|'ve|'m|'ll|'d)?|\p{N}{1,3}| ?[^\s\p{L}\p{N}]+[\r\n]*|\s*[\r\n]+|\s+(?!\S)|\s+`

// customFamilies is the registry. Add a family by embedding its vocab and a
// matcher; the routing in Counter.Count picks it up automatically.
var customFamilies = []customFamily{
	{
		id:     "kimi",
		vocab:  kimiVocab,
		patStr: kimiPatStr,
		// The router hands us the resolved model id, which for Cloudflare arrives
		// as "@cf/moonshotai/kimi-k2.7-code"; a substring match is enough and
		// covers plain "kimi-…" aliases too.
		matches: func(m string) bool { return strings.Contains(m, "kimi") },
	},
}

// customTokenizer lazily builds and caches a pkoukk Tiktoken for one family.
type customTokenizer struct {
	fam  customFamily
	once sync.Once
	enc  *tiktoken.Tiktoken
	err  error
}

var (
	customTokMu sync.Mutex
	customToks  = map[string]*customTokenizer{}
)

// customFamilyFor returns the tokenizer for the model's family, or (nil, false)
// when no embedded tiktoken vocab covers it.
func customFamilyFor(model string) (*customTokenizer, bool) {
	m := strings.ToLower(strings.TrimSpace(model))
	for i := range customFamilies {
		if customFamilies[i].matches(m) {
			customTokMu.Lock()
			ct := customToks[customFamilies[i].id]
			if ct == nil {
				ct = &customTokenizer{fam: customFamilies[i]}
				customToks[customFamilies[i].id] = ct
			}
			customTokMu.Unlock()
			return ct, true
		}
	}
	return nil, false
}

func (c *customTokenizer) get() (*tiktoken.Tiktoken, error) {
	c.once.Do(func() {
		ranks, max, err := parseTiktokenModel(c.fam.vocab)
		if err != nil {
			c.err = fmt.Errorf("tokencount: parse %s vocab: %w", c.fam.id, err)
			return
		}
		base := max + 1
		// Reserved special tokens occupy base..base+256; their names are
		// irrelevant to counting plain text, only their ids must not collide.
		special := make(map[string]int, 256)
		for i := 0; i < 256; i++ {
			special[fmt.Sprintf("<|reserved_token_%d|>", base+i)] = base + i
		}
		bpe, err := tiktoken.NewCoreBPE(ranks, special, c.fam.patStr)
		if err != nil {
			c.err = fmt.Errorf("tokencount: build %s bpe: %w", c.fam.id, err)
			return
		}
		encoding := &tiktoken.Encoding{
			Name:           c.fam.id,
			PatStr:         c.fam.patStr,
			MergeableRanks: ranks,
			SpecialTokens:  special,
		}
		specialSet := make(map[string]any, len(special))
		for k := range special {
			specialSet[k] = struct{}{}
		}
		c.enc = tiktoken.NewTiktoken(bpe, encoding, specialSet)
	})
	return c.enc, c.err
}

// Count returns the exact token count of text for this family.
func (c *customTokenizer) Count(text string) (int, error) {
	enc, err := c.get()
	if err != nil {
		return 0, err
	}
	// EncodeOrdinary: count the raw text, never interpreting special-token
	// markers inside user/tool content as control tokens.
	return len(enc.EncodeOrdinary(text)), nil
}

// parseTiktokenModel reads a "base64(token) rank" vocab into a rank map and
// returns the highest rank seen.
func parseTiktokenModel(data []byte) (map[string]int, int, error) {
	ranks := make(map[string]int, 170000)
	max := 0
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 1024*1024), 1024*1024)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) != 2 {
			continue
		}
		tok, err := base64.StdEncoding.DecodeString(fields[0])
		if err != nil {
			return nil, 0, fmt.Errorf("base64 %q: %w", fields[0], err)
		}
		rank, err := strconv.Atoi(fields[1])
		if err != nil {
			return nil, 0, fmt.Errorf("rank %q: %w", fields[1], err)
		}
		ranks[string(tok)] = rank
		if rank > max {
			max = rank
		}
	}
	if err := sc.Err(); err != nil {
		return nil, 0, err
	}
	if len(ranks) == 0 {
		return nil, 0, fmt.Errorf("empty vocab")
	}
	return ranks, max, nil
}
