package server

import (
	"strings"

	"github.com/tidert/tidert/runtime/internal/platform/strutil"
)

func cut(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func onlyDigits(s string) string { return strutil.OnlyDigits(s) }

func cinetString(m map[string]any, k string) string {
	if v, ok := m[k].(string); ok {
		return v
	}
	return ""
}

// receiptAlphabet is the alphabet of short codes people read and type: no 0, 1, I, L or O.
const receiptAlphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"
