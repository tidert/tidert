package index

import (
	"strings"
	"unicode"
)

var stopwords = func() map[string]struct{} {
	words := []string{
		"the", "a", "an", "and", "or", "of", "to", "for", "in", "on", "at",
		"by", "with", "from", "as", "is", "are", "be", "was", "were", "been",
		"this", "that", "these", "those", "it", "its", "into", "than", "then",
		"but", "so", "if", "my", "your", "our", "their", "his", "her", "will",
		"would", "can", "could", "do", "does", "did", "has", "have", "had",
		"not", "no", "i", "you", "he", "she", "we", "they", "me", "us", "them",
		"him", "about", "over", "per", "via", "out", "up",
		"le", "la", "les", "un", "une", "des", "du", "de", "et", "ou", "au",
		"aux", "ce", "cet", "cette", "ces", "mon", "ma", "mes", "ton", "ta",
		"tes", "son", "sa", "ses", "ne", "pas", "que", "qui", "dans", "sur",
		"pour", "par", "avec", "sans", "est", "sont", "je", "tu", "il", "elle",
		"nous", "vous", "ils", "elles", "se", "ses", "leur", "leurs",
	}
	m := make(map[string]struct{}, len(words))
	for _, w := range words {
		m[w] = struct{}{}
	}
	return m
}()

func isStopword(tok string) bool {
	_, ok := stopwords[tok]
	return ok
}

func tokenizeWithCamel(s string) []string {
	if s == "" {
		return nil
	}
	var out []string
	seen := make(map[string]struct{})
	add := func(tok string) {
		if len(tok) < 2 {
			return
		}
		lower := strings.ToLower(tok)
		if isStopword(lower) {
			return
		}
		if _, exists := seen[lower]; exists {
			return
		}
		seen[lower] = struct{}{}
		out = append(out, lower)
	}

	var buf strings.Builder
	prevLower := false
	for _, r := range s {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if prevLower && unicode.IsUpper(r) {
				if buf.Len() > 0 {
					add(buf.String())
					buf.Reset()
				}
			}
			buf.WriteRune(r)
			prevLower = unicode.IsLower(r) || unicode.IsDigit(r)
		default:
			if buf.Len() > 0 {
				add(buf.String())
				buf.Reset()
			}
			prevLower = false
		}
	}
	if buf.Len() > 0 {
		add(buf.String())
	}
	return out
}
