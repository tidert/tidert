package theme

type Theme struct {
	Name string

	Background        string
	BackgroundPanel   string
	BackgroundElement string

	BorderSubtle string
	Border       string
	BorderActive string

	Primary   string
	Secondary string
	Accent    string

	Text      string
	TextMuted string

	Error   string
	Warning string
	Success string
	Info    string

	PhaseThinking   string
	PhaseToolUse    string
	PhasePersisting string
	PhaseDone       string

	MarkdownText            string
	MarkdownHeading         string
	MarkdownLink            string
	MarkdownLinkText        string
	MarkdownCode            string
	MarkdownBlockQuote      string
	MarkdownEmph            string
	MarkdownStrong          string
	MarkdownHorizontalRule  string
	MarkdownListItem        string
	MarkdownListEnumeration string
	MarkdownImage           string
	MarkdownImageText       string
	MarkdownCodeBlock       string

	SyntaxComment     string
	SyntaxKeyword     string
	SyntaxFunction    string
	SyntaxVariable    string
	SyntaxString      string
	SyntaxNumber      string
	SyntaxType        string
	SyntaxOperator    string
	SyntaxPunctuation string

	DiffAdded            string
	DiffRemoved          string
	DiffContext          string
	DiffHunkHeader       string
	DiffHighlightAdded   string
	DiffHighlightRemoved string
	DiffAddedBg          string
	DiffRemovedBg        string
	DiffContextBg        string
	DiffLineNumber       string
}

func Default() *Theme {
	return &Theme{
		Name: "default-dark",

		Background:        "#0a0a0a",
		BackgroundPanel:   "#141414",
		BackgroundElement: "#1e1e1e",

		BorderSubtle: "#3c3c3c",
		Border:       "#484848",
		BorderActive: "#606060",

		Primary:   "#fab283",
		Secondary: "#5c9cf5",
		Accent:    "#9d7cd8",

		Text:      "#eeeeee",
		TextMuted: "#808080",

		Error:   "#e06c75",
		Warning: "#f5a742",
		Success: "#7fd88f",
		Info:    "#56b6c2",

		PhaseThinking:   "#56b6c2",
		PhaseToolUse:    "#9d7cd8",
		PhasePersisting: "#f5a742",
		PhaseDone:       "#7fd88f",

		MarkdownText:            "#eeeeee",
		MarkdownHeading:         "#9d7cd8",
		MarkdownLink:            "#fab283",
		MarkdownLinkText:        "#56b6c2",
		MarkdownCode:            "#7fd88f",
		MarkdownBlockQuote:      "#e5c07b",
		MarkdownEmph:            "#e5c07b",
		MarkdownStrong:          "#f5a742",
		MarkdownHorizontalRule:  "#808080",
		MarkdownListItem:        "#fab283",
		MarkdownListEnumeration: "#56b6c2",
		MarkdownImage:           "#fab283",
		MarkdownImageText:       "#56b6c2",
		MarkdownCodeBlock:       "#eeeeee",

		SyntaxComment:     "#808080",
		SyntaxKeyword:     "#9d7cd8",
		SyntaxFunction:    "#fab283",
		SyntaxVariable:    "#e06c75",
		SyntaxString:      "#7fd88f",
		SyntaxNumber:      "#f5a742",
		SyntaxType:        "#e5c07b",
		SyntaxOperator:    "#56b6c2",
		SyntaxPunctuation: "#eeeeee",

		DiffAdded:            "#4fd6be",
		DiffRemoved:          "#c53b53",
		DiffContext:          "#828bb8",
		DiffHunkHeader:       "#828bb8",
		DiffHighlightAdded:   "#b8db87",
		DiffHighlightRemoved: "#e26a75",
		DiffAddedBg:          "#20303b",
		DiffRemovedBg:        "#37222c",
		DiffContextBg:        "#141414",
		DiffLineNumber:       "#1e1e1e",
	}
}
