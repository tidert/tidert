package tokenizer

import (
	"encoding/json"
	"fmt"
	"os"
)

type Tokenizer interface {
	Encode(text string) (ids, mask, types []int64, seqLen int)
	EncodePair(a, b string) (ids, mask, types []int64, seqLen int)
}

func Load(tokenizerJSONPath string) (Tokenizer, error) {
	raw, err := os.ReadFile(tokenizerJSONPath)
	if err != nil {
		return nil, err
	}
	var head struct {
		Model struct {
			Type string `json:"type"`
		} `json:"model"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return nil, fmt.Errorf("tokenizer: parse %s: %w", tokenizerJSONPath, err)
	}
	switch head.Model.Type {
	case "Unigram":
		return newUnigramFromBytes(raw)
	case "WordPiece":
		return newWordPieceFromBytes(raw)
	default:
		return nil, fmt.Errorf("tokenizer: unsupported model type %q", head.Model.Type)
	}
}
