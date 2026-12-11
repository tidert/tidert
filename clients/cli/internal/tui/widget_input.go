package tui

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/tidert/tidert/clients/cli/internal/theme"
)

const defaultCtxWindow = 8192

type Input struct {
	theme *theme.Theme
	ta    textarea.Model

	Submitted bool

	history []string
	histIdx int
	draft   string

	mode string

	ctxUsed   int
	ctxWindow int

	queued int
}

func (i *Input) SetMode(label string) { i.mode = label }

func (i *Input) SetQueued(n int) { i.queued = n }

func (i *Input) SetContext(used, window int) {
	i.ctxUsed = used
	i.ctxWindow = window
}

func NewInput(t *theme.Theme) *Input {
	ta := textarea.New()
	ta.Placeholder = "Type a message..."
	ta.SetHeight(2)
	ta.ShowLineNumbers = false
	ta.CharLimit = 8192

	ta.Prompt = ""
	style := func(s textarea.StyleState) textarea.StyleState {
		s.Base = lipgloss.NewStyle()
		s.Text = lipgloss.NewStyle().Foreground(lipgloss.Color(t.Text))
		s.CursorLine = lipgloss.NewStyle()
		s.EndOfBuffer = lipgloss.NewStyle()
		s.Placeholder = lipgloss.NewStyle().Foreground(lipgloss.Color(t.TextMuted))
		return s
	}
	st := ta.Styles()
	st.Focused = style(st.Focused)
	st.Blurred = style(st.Blurred)
	ta.SetStyles(st)
	ta.Focus()
	return &Input{theme: t, ta: ta}
}

func (i *Input) SetWidth(w int) {
	if w < 20 {
		w = 20
	}

	inner := w - 4
	if inner < 10 {
		inner = 10
	}
	i.ta.SetWidth(inner)
}

func (i *Input) Update(msg tea.Msg) tea.Cmd {
	if km, ok := msg.(tea.KeyMsg); ok {
		switch km.String() {
		case "enter":
			content := strings.TrimSpace(i.ta.Value())
			if content != "" {
				i.Submitted = true
			}
			return nil
		case "up":
			if i.historyPrev() {
				return nil
			}
		case "down":
			if i.historyNext() {
				return nil
			}
		case "ctrl+u":

			i.ta.Reset()
			i.histIdx = len(i.history)
			return nil
		}
	}
	var cmd tea.Cmd
	i.ta, cmd = i.ta.Update(msg)

	if km, ok := msg.(tea.KeyMsg); ok {
		switch km.String() {
		case "up", "down", "left", "right", "home", "end", "pgup", "pgdown":
		default:
			i.histIdx = len(i.history)
		}
	}
	return cmd
}

func (i *Input) Remember(s string) {
	s = strings.TrimSpace(s)
	if s == "" {
		return
	}
	if n := len(i.history); n == 0 || i.history[n-1] != s {
		i.history = append(i.history, s)
	}
	i.histIdx = len(i.history)
	i.draft = ""
}

func (i *Input) historyPrev() bool {
	if len(i.history) == 0 || i.ta.Line() != 0 {
		return false
	}
	if i.histIdx == len(i.history) {
		i.draft = i.ta.Value()
	}
	if i.histIdx == 0 {
		return true
	}
	i.histIdx--
	i.ta.SetValue(i.history[i.histIdx])
	i.ta.CursorEnd()
	return true
}

func (i *Input) historyNext() bool {
	if i.histIdx >= len(i.history) || i.ta.Line() != i.ta.LineCount()-1 {
		return false
	}
	i.histIdx++
	if i.histIdx == len(i.history) {
		i.ta.SetValue(i.draft)
	} else {
		i.ta.SetValue(i.history[i.histIdx])
	}
	i.ta.CursorEnd()
	return true
}

func (i *Input) Insert(s string) {
	i.ta.InsertString(s)
}

func (i *Input) Blur()  { i.ta.Blur() }
func (i *Input) Focus() { i.ta.Focus() }

func (i *Input) Submit() (string, bool) {
	if !i.Submitted {
		return "", false
	}
	i.Submitted = false
	content := strings.TrimSpace(i.ta.Value())
	i.ta.Reset()
	return content, true
}

func (i *Input) View() string {

	inner := i.ta.View() + "\n" + i.footer()
	return lipgloss.NewStyle().
		Background(lipgloss.Color(i.theme.BackgroundElement)).
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color(i.theme.BorderActive)).
		Padding(0, 1).
		Width(i.ta.Width() + 4).
		Render(inner)
}

func (i *Input) footer() string {
	w := i.ta.Width()

	bg := lipgloss.NewStyle().Background(lipgloss.Color(i.theme.BackgroundElement))
	muted := bg.Foreground(lipgloss.Color(i.theme.TextMuted)).Faint(true)
	hints := muted.Render("↵ send · ⇧↵ newline · ^u clear")

	if i.mode != "" {
		chip := bg.Foreground(lipgloss.Color(i.theme.Secondary)).Bold(true).
			Render("[" + i.mode + "]")
		hints = chip + muted.Render(" ⇧⇥  ") + hints
	}

	if i.queued > 0 {
		q := bg.Foreground(lipgloss.Color(i.theme.Accent)).Bold(true).
			Render(fmt.Sprintf("⋯ %d queued", i.queued))
		hints = q + muted.Render("   ") + hints
	}

	window := i.ctxWindow
	if window <= 0 {
		window = defaultCtxWindow
	}
	cc := i.theme.TextMuted
	switch {
	case i.ctxUsed*100 >= window*90:
		cc = i.theme.Error
	case i.ctxUsed*100 >= window*75:
		cc = i.theme.Warning
	}
	counter := bg.Foreground(lipgloss.Color(cc)).Faint(true).
		Render(fmt.Sprintf("ctx %s/%s", humanizeTokens(i.ctxUsed), humanizeTokens(window)))

	gap := w - lipgloss.Width(hints) - lipgloss.Width(counter)
	if gap < 1 {
		gap = 1
	}
	return hints + bg.Render(strings.Repeat(" ", gap)) + counter
}

func (i *Input) Height() int {
	return i.ta.Height() + 3
}

func (i *Input) Value() string {
	return i.ta.Value()
}

func (i *Input) CharLimit() int {
	return i.ta.CharLimit
}
