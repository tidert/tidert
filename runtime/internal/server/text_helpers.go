package server

import (
	"crypto/rand"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/strutil"
)

func cut(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func foldAccents(s string) string { return strutil.FoldAccents(s) }

func jsonObjectIn(s string) string {
	s = stripCodeFence(strings.TrimSpace(s))
	i, j := strings.Index(s, "{"), strings.LastIndex(s, "}")
	if i < 0 || j <= i {
		return ""
	}
	return s[i : j+1]
}

func securityNumber(phone string) string {
	digits := onlyDigits(phone)
	if len(digits) < 8 {
		return phone
	}
	return "+" + digits[:3] + " ••• " + digits[len(digits)-4:]
}

func onlyDigits(s string) string { return strutil.OnlyDigits(s) }

func cinetString(m map[string]any, k string) string {
	if v, ok := m[k].(string); ok {
		return v
	}
	return ""
}

func randomCode(prefix string) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	out := make([]byte, 0, 9)
	for i, c := range b {
		if i == 4 {
			out = append(out, '-')
		}
		out = append(out, receiptAlphabet[int(c)%len(receiptAlphabet)])
	}
	return prefix + string(out)
}

// receiptAlphabet is the alphabet of short codes people read and type: no 0, 1, I, L or O.
const receiptAlphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"

func stripCodeFence(s string) string {
	t := strings.TrimSpace(s)
	if !strings.HasPrefix(t, "```") {
		return t
	}
	t = strings.TrimPrefix(t, "```")
	if i := strings.IndexByte(t, '\n'); i >= 0 {
		t = t[i+1:]
	}
	if j := strings.LastIndex(t, "```"); j >= 0 {
		t = t[:j]
	}
	return strings.TrimSpace(t)
}
