package render

import (
	"strings"
	"sync"

	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/glamour/ansi"

	"github.com/tidert/tidert/clients/cli/internal/theme"
)

type rendererKey struct {
	width int
	theme *theme.Theme
	bg    string
}

var (
	rendererMu    sync.Mutex
	rendererCache = map[rendererKey]*glamour.TermRenderer{}
)

func Markdown(md string, width int, t *theme.Theme, bg string) string {
	if md == "" {
		return ""
	}
	if width <= 0 {
		width = 80
	}
	if t == nil {
		t = theme.Default()
	}
	rendererMu.Lock()
	defer rendererMu.Unlock()
	key := rendererKey{width: width, theme: t, bg: bg}
	r := rendererCache[key]
	if r == nil {
		var err error
		r, err = glamour.NewTermRenderer(
			glamour.WithStyles(markdownStyle(t, bg)),
			glamour.WithWordWrap(width),
			glamour.WithChromaFormatter("terminal16m"),
			glamour.WithEmoji(),
		)
		if err != nil {
			return md
		}
		rendererCache[key] = r
	}

	out, err := r.Render(wrapCodeFences(md, width-4))
	if err != nil {
		return md
	}
	return out
}

func wrapCodeFences(md string, width int) string {
	if width < 8 || !strings.Contains(md, "```") {
		return md
	}
	lines := strings.Split(md, "\n")
	out := make([]string, 0, len(lines))
	inFence := false
	for _, ln := range lines {
		if strings.HasPrefix(strings.TrimSpace(ln), "```") {
			inFence = !inFence
			out = append(out, ln)
			continue
		}
		if !inFence {
			out = append(out, ln)
			continue
		}
		r := []rune(ln)
		for len(r) > width {
			out = append(out, string(r[:width]))
			r = r[width:]
		}
		out = append(out, string(r))
	}
	return strings.Join(out, "\n")
}

func sp(s string) *string { v := s; return &v }
func bp(v bool) *bool     { return &v }
func up(v uint) *uint     { return &v }

func markdownStyle(t *theme.Theme, bg string) ansi.StyleConfig {
	var docBg *string
	if bg != "" {
		docBg = sp(bg)
	}
	return ansi.StyleConfig{
		Document: ansi.StyleBlock{
			StylePrimitive: ansi.StylePrimitive{Color: sp(t.MarkdownText), BackgroundColor: docBg},
			Margin:         up(0),
		},
		BlockQuote: ansi.StyleBlock{
			StylePrimitive: ansi.StylePrimitive{Color: sp(t.MarkdownBlockQuote), Italic: bp(true)},
			IndentToken:    sp("┃ "),
		},
		Paragraph: ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: sp(t.MarkdownText)}},
		List: ansi.StyleList{
			StyleBlock:  ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: sp(t.MarkdownText)}},
			LevelIndent: 2,
		},

		Heading:        ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: sp(t.MarkdownHeading), Bold: bp(true)}},
		H1:             ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: sp(t.MarkdownHeading), Bold: bp(true), Underline: bp(true)}},
		H2:             ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: sp(t.MarkdownHeading), Bold: bp(true)}},
		H3:             ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: sp(t.MarkdownHeading), Bold: bp(true)}},
		H4:             ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: sp(t.MarkdownHeading), Bold: bp(true)}},
		H5:             ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: sp(t.MarkdownHeading), Bold: bp(true)}},
		H6:             ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: sp(t.MarkdownHeading), Bold: bp(true)}},
		Text:           ansi.StylePrimitive{Color: sp(t.MarkdownText)},
		Strikethrough:  ansi.StylePrimitive{CrossedOut: bp(true), Faint: bp(true)},
		Emph:           ansi.StylePrimitive{Color: sp(t.MarkdownEmph), Italic: bp(true)},
		Strong:         ansi.StylePrimitive{Color: sp(t.MarkdownStrong), Bold: bp(true)},
		HorizontalRule: ansi.StylePrimitive{Color: sp(t.MarkdownHorizontalRule), Format: "\n────────\n"},
		Item:           ansi.StylePrimitive{Color: sp(t.MarkdownListItem), BlockPrefix: "• "},
		Enumeration:    ansi.StylePrimitive{Color: sp(t.MarkdownListEnumeration), BlockPrefix: ". "},
		Task:           ansi.StyleTask{Ticked: "[✓] ", Unticked: "[ ] "},
		Link:           ansi.StylePrimitive{Color: sp(t.MarkdownLink), Underline: bp(true)},
		LinkText:       ansi.StylePrimitive{Color: sp(t.MarkdownLinkText), Bold: bp(true)},
		Image:          ansi.StylePrimitive{Color: sp(t.MarkdownImage), Underline: bp(true)},
		ImageText:      ansi.StylePrimitive{Color: sp(t.MarkdownImageText), Format: "🖼 {{.text}}"},
		Code: ansi.StyleBlock{
			StylePrimitive: ansi.StylePrimitive{Color: sp(t.MarkdownCode)},
		},
		CodeBlock: ansi.StyleCodeBlock{
			StyleBlock: ansi.StyleBlock{
				StylePrimitive: ansi.StylePrimitive{Color: sp(t.MarkdownCodeBlock)},
				Margin:         up(1),
			},
			Chroma: &ansi.Chroma{
				Text:                ansi.StylePrimitive{Color: sp(t.MarkdownCodeBlock)},
				Comment:             ansi.StylePrimitive{Color: sp(t.SyntaxComment)},
				CommentPreproc:      ansi.StylePrimitive{Color: sp(t.SyntaxKeyword)},
				Keyword:             ansi.StylePrimitive{Color: sp(t.SyntaxKeyword)},
				KeywordReserved:     ansi.StylePrimitive{Color: sp(t.SyntaxKeyword)},
				KeywordNamespace:    ansi.StylePrimitive{Color: sp(t.SyntaxKeyword)},
				KeywordType:         ansi.StylePrimitive{Color: sp(t.SyntaxType)},
				Operator:            ansi.StylePrimitive{Color: sp(t.SyntaxOperator)},
				Punctuation:         ansi.StylePrimitive{Color: sp(t.SyntaxPunctuation)},
				Name:                ansi.StylePrimitive{Color: sp(t.SyntaxVariable)},
				NameBuiltin:         ansi.StylePrimitive{Color: sp(t.SyntaxType)},
				NameTag:             ansi.StylePrimitive{Color: sp(t.SyntaxKeyword)},
				NameAttribute:       ansi.StylePrimitive{Color: sp(t.SyntaxFunction)},
				NameClass:           ansi.StylePrimitive{Color: sp(t.SyntaxType)},
				NameConstant:        ansi.StylePrimitive{Color: sp(t.SyntaxNumber)},
				NameDecorator:       ansi.StylePrimitive{Color: sp(t.SyntaxFunction)},
				NameFunction:        ansi.StylePrimitive{Color: sp(t.SyntaxFunction)},
				LiteralNumber:       ansi.StylePrimitive{Color: sp(t.SyntaxNumber)},
				LiteralString:       ansi.StylePrimitive{Color: sp(t.SyntaxString)},
				LiteralStringEscape: ansi.StylePrimitive{Color: sp(t.SyntaxKeyword)},
				GenericDeleted:      ansi.StylePrimitive{Color: sp(t.DiffRemoved)},
				GenericInserted:     ansi.StylePrimitive{Color: sp(t.DiffAdded)},
				GenericEmph:         ansi.StylePrimitive{Italic: bp(true)},
				GenericStrong:       ansi.StylePrimitive{Bold: bp(true)},
			},
		},
		Table: ansi.StyleTable{
			StyleBlock:      ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: sp(t.MarkdownText)}},
			CenterSeparator: sp("┼"),
			ColumnSeparator: sp("│"),
			RowSeparator:    sp("─"),
		},
	}
}
