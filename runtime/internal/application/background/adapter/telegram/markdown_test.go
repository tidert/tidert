package telegram

import "testing"

func TestToTelegramHTML(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"plain text unchanged", "hello there", "hello there"},
		{"bold", "this is **important**", "this is <b>important</b>"},
		{"italic star", "this is *emphasized*", "this is <i>emphasized</i>"},
		{"italic underscore", "this is _emphasized_", "this is <i>emphasized</i>"},
		{"strikethrough", "no longer ~~true~~", "no longer <s>true</s>"},
		{"inline code", "run `go build ./...` now", "run <code>go build ./...</code> now"},
		{
			// Telegram's HTML mode only requires escaping &, <, > in text
			// content - a literal quote is not special outside an
			// attribute value, so it passes through unescaped here.
			"fenced code block",
			"```\nfmt.Println(\"hi\")\n```",
			`<pre>fmt.Println("hi")</pre>`,
		},
		{
			"fenced code block with language tag",
			"```go\nx := 1\n```",
			"<pre>x := 1</pre>",
		},
		{
			"link",
			"see [the docs](https://example.com/x)",
			`see <a href="https://example.com/x">the docs</a>`,
		},
		{
			"code content is never re-interpreted as markdown",
			"`*not bold*`",
			"<code>*not bold*</code>",
		},
		{
			"literal HTML-significant characters are escaped",
			"a < b && b > c",
			"a &lt; b &amp;&amp; b &gt; c",
		},
		{
			"bold does not eat a lone asterisk",
			"one * two ** three **",
			"one * two <b> three </b>",
		},
		{
			"unclosed emphasis is left as literal text, never breaks",
			"this **never closes",
			"this **never closes",
		},
		{
			"mixed formatting in one message",
			"**Status**: `ok` - see [details](https://x.test)",
			`<b>Status</b>: <code>ok</code> - see <a href="https://x.test">details</a>`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := toTelegramHTML(c.in); got != c.want {
				t.Errorf("toTelegramHTML(%q)\n got:  %q\n want: %q", c.in, got, c.want)
			}
		})
	}
}

// The one property that matters more than any individual case above: this
// must never produce HTML with an unescaped &, <, or > outside of the tags
// this function itself emits - that's what makes a Telegram sendMessage
// call with parse_mode=HTML fail outright (see Send's fallback-to-plain
// comment). A cheap proxy: every literal & in the input must appear as
// &amp; (or as part of &lt;/&gt; it already produced) in the output.
func TestToTelegramHTML_NeverLeavesRawAmpersand(t *testing.T) {
	in := "Q&A: is 3 < 5 > 1 true? **yes & no**"
	got := toTelegramHTML(in)
	// crude but sufficient: count raw '&' not immediately followed by a
	// known entity name.
	for i := 0; i < len(got); i++ {
		if got[i] != '&' {
			continue
		}
		rest := got[i:]
		if len(rest) >= 5 && rest[:5] == "&amp;" {
			continue
		}
		if len(rest) >= 4 && rest[:4] == "&lt;" {
			continue
		}
		if len(rest) >= 4 && rest[:4] == "&gt;" {
			continue
		}
		t.Fatalf("raw unescaped & at byte %d in %q", i, got)
	}
}
