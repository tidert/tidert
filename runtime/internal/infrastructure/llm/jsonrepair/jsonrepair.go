// Package jsonrepair rescues the class of malformed JSON that models emit when
// they double-encode a shell command inside tool-call arguments. It lives in a
// leaf package so every tool-call arg decoder can share one implementation:
// the native path (bifrost.decodeArgs), the nested `params` path
// (meta.coerceParams), and the text-format parsers (toolcall.objToArgs).
package jsonrepair

import "strings"

// RepairJSONStrings re-escapes only the model's mistakes — a lone backslash
// before a non-escape char (e.g. `\%` from a botched `\"`), or a raw
// newline/CR/tab left inside a string — so a payload json.Unmarshal rejected
// can be retried. It never corrupts a valid escape, and returns the input
// unchanged when there is nothing to fix.
func Strings(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 16)
	inString := false
	escaped := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !inString {
			if c == '"' {
				inString = true
			}
			b.WriteByte(c)
			continue
		}
		if escaped {
			// A backslash is only valid before one of JSON's escape chars.
			// A lone `\` before another char is the model's mistake; the only
			// sane reading is a literal backslash, so promote `\x` → `\\x`.
			switch c {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't', 'u':
				b.WriteByte(c)
			default:
				b.WriteByte('\\')
				b.WriteByte(c)
			}
			escaped = false
			continue
		}
		switch c {
		case '\\':
			escaped = true
			b.WriteByte(c)
		case '"':
			inString = false
			b.WriteByte(c)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}
