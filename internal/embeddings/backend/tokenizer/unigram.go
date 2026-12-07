package tokenizer

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"golang.org/x/text/unicode/norm"
)

const metaspace = "▁"

const defaultMaxSeq = 512

const pieceRuneCap = 64

type Unigram struct {
	piece2id      map[string]int
	scores        []float32
	unkID         int
	bosID         int
	eosID         int
	maxPieceRunes int
	maxSeq        int
}

func NewUnigram(tokenizerJSONPath string) (*Unigram, error) {
	raw, err := os.ReadFile(tokenizerJSONPath)
	if err != nil {
		return nil, err
	}
	return newUnigramFromBytes(raw)
}

func newUnigramFromBytes(raw []byte) (*Unigram, error) {
	var doc struct {
		Model struct {
			Type  string              `json:"type"`
			UnkID int                 `json:"unk_id"`
			Vocab [][]json.RawMessage `json:"vocab"`
		} `json:"model"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("tokenizer: parse unigram: %w", err)
	}
	if doc.Model.Type != "Unigram" {
		return nil, fmt.Errorf("tokenizer: expected Unigram model, got %q", doc.Model.Type)
	}
	if len(doc.Model.Vocab) == 0 {
		return nil, fmt.Errorf("tokenizer: empty vocab")
	}

	t := &Unigram{
		piece2id: make(map[string]int, len(doc.Model.Vocab)),
		scores:   make([]float32, len(doc.Model.Vocab)),
		unkID:    doc.Model.UnkID,
		maxSeq:   defaultMaxSeq,
	}
	for i, entry := range doc.Model.Vocab {
		if len(entry) != 2 {
			return nil, fmt.Errorf("tokenizer: vocab[%d] malformed", i)
		}
		var piece string
		if err := json.Unmarshal(entry[0], &piece); err != nil {
			return nil, fmt.Errorf("tokenizer: vocab[%d] piece: %w", i, err)
		}
		var score float64
		if err := json.Unmarshal(entry[1], &score); err != nil {
			return nil, fmt.Errorf("tokenizer: vocab[%d] score: %w", i, err)
		}
		t.piece2id[piece] = i
		t.scores[i] = float32(score)
		if n := len([]rune(piece)); n > t.maxPieceRunes {
			t.maxPieceRunes = n
		}
	}
	t.bosID = t.lookup("<s>", 0)
	t.eosID = t.lookup("</s>", 2)
	if _, ok := t.piece2id["<unk>"]; ok && t.unkID == 0 {
		t.unkID = t.piece2id["<unk>"]
	}
	if t.maxPieceRunes <= 0 || t.maxPieceRunes > pieceRuneCap {
		t.maxPieceRunes = pieceRuneCap
	}
	return t, nil
}

func (t *Unigram) lookup(piece string, def int) int {
	if id, ok := t.piece2id[piece]; ok {
		return id
	}
	return def
}

func (t *Unigram) Encode(text string) (ids, mask, types []int64, seqLen int) {
	ids = make([]int64, 0, 16)
	ids = append(ids, int64(t.bosID))
	ids = t.encodeWords(text, ids, t.maxSeq-1)
	ids = append(ids, int64(t.eosID))
	return finalize(ids)
}

func (t *Unigram) EncodePair(a, b string) (ids, mask, types []int64, seqLen int) {
	ids = make([]int64, 0, 32)
	ids = append(ids, int64(t.bosID))
	ids = t.encodeWords(a, ids, t.maxSeq-4)
	ids = append(ids, int64(t.eosID), int64(t.eosID))
	ids = t.encodeWords(b, ids, t.maxSeq-1)
	ids = append(ids, int64(t.eosID))
	return finalize(ids)
}

func (t *Unigram) encodeWords(text string, ids []int64, limit int) []int64 {
	for _, word := range strings.Fields(norm.NFKC.String(text)) {
		if len(ids) >= limit {
			break
		}
		for _, id := range t.viterbi([]rune(metaspace + word)) {
			if len(ids) >= limit {
				break
			}
			ids = append(ids, int64(id))
		}
	}
	return ids
}

func finalize(ids []int64) (out, mask, types []int64, seqLen int) {
	seqLen = len(ids)
	mask = make([]int64, seqLen)
	types = make([]int64, seqLen)
	for i := range mask {
		mask[i] = 1
	}
	return ids, mask, types, seqLen
}

func (t *Unigram) viterbi(word []rune) []int {
	n := len(word)
	if n == 0 {
		return nil
	}
	const negInf = -1e30
	best := make([]float64, n+1)
	backPos := make([]int, n+1)
	backID := make([]int, n+1)
	for i := 1; i <= n; i++ {
		best[i] = negInf
		backPos[i] = -1
	}

	for i := 0; i < n; i++ {
		if best[i] <= negInf/2 {
			continue
		}
		jmax := i + t.maxPieceRunes
		if jmax > n {
			jmax = n
		}
		for j := i + 1; j <= jmax; j++ {
			if id, ok := t.piece2id[string(word[i:j])]; ok {
				if score := best[i] + float64(t.scores[id]); score > best[j] {
					best[j] = score
					backPos[j] = i
					backID[j] = id
				}
			}
		}

		if _, ok := t.piece2id[string(word[i:i+1])]; !ok {
			if score := best[i] + float64(t.scores[t.unkID]) - 10.0; score > best[i+1] {
				best[i+1] = score
				backPos[i+1] = i
				backID[i+1] = t.unkID
			}
		}
	}

	var rev []int
	for pos := n; pos > 0; {
		pi := backPos[pos]
		if pi < 0 {
			rev = append(rev, t.unkID)
			pos--
			continue
		}
		rev = append(rev, backID[pos])
		pos = pi
	}
	for l, r := 0, len(rev)-1; l < r; l, r = l+1, r-1 {
		rev[l], rev[r] = rev[r], rev[l]
	}
	return rev
}
