//go:build !localtok

package tokencount

import "fmt"

type LocalHF struct{}

func NewLocalHF(cacheDir string) *LocalHF {
	return &LocalHF{}
}

func (l *LocalHF) Count(text, model string) (int, error) {
	return 0, fmt.Errorf("tokencount: local HF tokenizer support not compiled in (build with -tags localtok)")
}

func (l *LocalHF) CountConversation(model string, messages []ChatMessage, toolSchemas []string) (int, bool) {
	return 0, false
}
