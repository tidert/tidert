package telegram

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	fencedCodeRe = regexp.MustCompile("(?s)```[a-zA-Z0-9_+-]*\n?(.*?)```")
	inlineCodeRe = regexp.MustCompile("`([^`\n]+)`")
	linkRe       = regexp.MustCompile(`\[([^\]]+)\]\(([^)\s]+)\)`)
	boldRe       = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	strikeRe     = regexp.MustCompile(`~~([^~]+)~~`)
	italicStarRe = regexp.MustCompile(`\*([^*\n]+)\*`)
	italicUscRe  = regexp.MustCompile(`_([^_\n]+)_`)
)

// toTelegramHTML converts the small subset of Markdown an LLM chat reply
// realistically uses (bold, italic, strikethrough, inline/fenced code,
// links) into Telegram's `parse_mode: HTML` dialect
// (https://core.telegram.org/bots/api#html-style) - a fixed, narrow tag
// whitelist. Deliberately NOT MarkdownV2: that mode requires escaping
// ~20 punctuation characters, and a single miss anywhere in an LLM's
// free-form reply makes the whole send fail with a 400 - HTML only needs
// &/</> escaped, so it fails closed to "looks a bit plain" instead of
// "never sent." Anything outside this subset (headers, lists, tables,
// nested emphasis) is left as literal text: safe, never breaks the send.
func toTelegramHTML(md string) string {
	// Code spans/blocks are extracted FIRST and stashed behind opaque
	// placeholders unreachable by the regexes below: their content must be
	// HTML-escaped but never re-interpreted as further Markdown (a `*`
	// inside a code sample must stay a literal asterisk, not become <i>).
	var blocks []string
	protect := func(html string) string {
		blocks = append(blocks, html)
		return "\x00" + strconv.Itoa(len(blocks)-1) + "\x00"
	}
	md = fencedCodeRe.ReplaceAllStringFunc(md, func(m string) string {
		sub := fencedCodeRe.FindStringSubmatch(m)
		return protect("<pre>" + escapeHTML(strings.Trim(sub[1], "\n")) + "</pre>")
	})
	md = inlineCodeRe.ReplaceAllStringFunc(md, func(m string) string {
		sub := inlineCodeRe.FindStringSubmatch(m)
		return protect("<code>" + escapeHTML(sub[1]) + "</code>")
	})

	// Escape the remainder as plain text FIRST, then layer real tags on top
	// via regex - Markdown's own delimiters (* _ ~ [ ] ( )) aren't
	// HTML-special, so they survive escaping untouched and are safe to
	// match afterwards. Bold before single-star italic, or "**x**" would
	// half-match as italic first and leave a stray asterisk.
	md = escapeHTML(md)
	md = linkRe.ReplaceAllString(md, `<a href="$2">$1</a>`)
	md = boldRe.ReplaceAllString(md, `<b>$1</b>`)
	md = strikeRe.ReplaceAllString(md, `<s>$1</s>`)
	md = italicStarRe.ReplaceAllString(md, `<i>$1</i>`)
	md = italicUscRe.ReplaceAllString(md, `<i>$1</i>`)

	for i, html := range blocks {
		md = strings.ReplaceAll(md, "\x00"+strconv.Itoa(i)+"\x00", html)
	}
	return md
}

func escapeHTML(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	return s
}
