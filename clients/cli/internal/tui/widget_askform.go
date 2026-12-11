package tui

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/tidert/tidert/clients/cli/internal/theme"
)

type AskForm struct {
	theme    *theme.Theme
	id       string
	question string
	isForm   bool
	fields   []*askField
	active   int

	ta textarea.Model

	bg lipgloss.Style

	qScroll     int
	qScrollable bool

	submitting bool
}

type fieldKind int

const (
	fieldText fieldKind = iota
	fieldTextarea
	fieldSelect
	fieldMultiSelect
	fieldNumber
	fieldBoolean
)

type askField struct {
	name    string
	label   string
	kind    fieldKind
	options []string

	text    string
	selIdx  int
	checked map[int]bool
}

func NewAskForm(t *theme.Theme, payload map[string]any) *AskForm {
	id := mapStr(payload, "id")
	if id == "" {
		return nil
	}
	f := &AskForm{theme: t, id: id, question: mapStr(payload, "reason")}

	inner, _ := payload["payload"].(map[string]any)
	content := mapStr(inner, "content")
	choices := stringSlice(inner["choices"])
	allowMultiple, _ := inner["allow_multiple"].(bool)
	form := mapSlice(inner["form"])

	switch {
	case len(form) > 0:
		f.isForm = true
		for _, raw := range form {
			f.fields = append(f.fields, fieldFromSchema(raw))
		}
	case len(choices) > 0 && allowMultiple:
		f.fields = []*askField{{kind: fieldMultiSelect, options: choices, checked: map[int]bool{}}}
	case len(choices) > 0:
		f.fields = []*askField{{kind: fieldSelect, options: choices}}
	case content != "":
		f.fields = []*askField{{kind: fieldTextarea, text: content}}
	default:
		f.fields = []*askField{{kind: fieldText}}
	}
	if len(f.fields) == 0 {
		f.fields = []*askField{{kind: fieldText}}
	}

	f.ta = newFieldEditor(t)
	f.focus(0)
	return f
}

func fieldFromSchema(raw map[string]any) *askField {
	fld := &askField{
		name:    mapStr(raw, "name"),
		label:   mapStr(raw, "label"),
		options: stringSlice(raw["options"]),
		checked: map[int]bool{},
	}
	if fld.label == "" {
		fld.label = fld.name
	}
	switch strings.ToLower(mapStr(raw, "type")) {
	case "textarea", "multiline", "text_area":
		fld.kind = fieldTextarea
	case "select", "choice", "dropdown", "enum":
		fld.kind = fieldSelect
	case "multiselect", "multi_select", "checkboxes", "multichoice":
		fld.kind = fieldMultiSelect
	case "number", "int", "integer", "float":
		fld.kind = fieldNumber
	case "boolean", "bool", "confirm", "toggle":
		fld.kind = fieldBoolean
	default:
		if len(fld.options) > 0 {
			fld.kind = fieldSelect
		} else {
			fld.kind = fieldText
		}
	}

	switch v := raw["default"].(type) {
	case string:
		fld.text = v
		fld.selIdx = indexOf(fld.options, v)
	case bool:
		if v {
			fld.selIdx = 1
		}
	case float64:
		fld.text = strconv.FormatFloat(v, 'f', -1, 64)
	}
	return fld
}

func newFieldEditor(t *theme.Theme) textarea.Model {
	ta := textarea.New()
	ta.ShowLineNumbers = false
	ta.CharLimit = 8192
	ta.SetHeight(1)
	return ta
}

func (f *AskForm) ID() string { return f.id }

func (f *AskForm) focus(i int) {
	if i < 0 {
		i = 0
	}
	if i >= len(f.fields) {
		i = len(f.fields) - 1
	}
	f.active = i
	fld := f.fields[i]
	if fld.kind == fieldText || fld.kind == fieldTextarea || fld.kind == fieldNumber {
		h := 1
		if fld.kind == fieldTextarea {
			h = 4
		}
		f.ta.SetHeight(h)
		f.ta.SetValue(fld.text)
		f.ta.CursorEnd()
		f.ta.Focus()
	} else {
		f.ta.Blur()
	}
}

func (f *AskForm) saveActive() {
	fld := f.fields[f.active]
	if fld.kind == fieldText || fld.kind == fieldTextarea || fld.kind == fieldNumber {
		fld.text = f.ta.Value()
	}
}

type AskFormAction struct {
	Cancelled bool
	Submit    bool
	Answer    string
}

func (f *AskForm) SetWidth(w int) {
	inner := w - 8
	if inner < 16 {
		inner = 16
	}
	if inner > 96 {
		inner = 96
	}
	f.ta.SetWidth(inner)
}

func (f *AskForm) Update(msg tea.Msg) AskFormAction {
	if f.submitting {
		return AskFormAction{}
	}
	km, ok := msg.(tea.KeyMsg)
	if !ok {

		f.ta, _ = f.ta.Update(msg)
		return AskFormAction{}
	}

	fld := f.fields[f.active]
	key := km.String()

	switch key {
	case "esc":
		return AskFormAction{Cancelled: true}
	case "ctrl+d":
		f.saveActive()
		return AskFormAction{Submit: true, Answer: f.assemble()}
	case "pgup", "ctrl+up":
		f.qScroll--
		return AskFormAction{}
	case "pgdown", "ctrl+down":
		f.qScroll++
		return AskFormAction{}
	case "tab", "shift+tab":
		if len(f.fields) > 1 {
			f.saveActive()
			if key == "tab" {
				f.focus((f.active + 1) % len(f.fields))
			} else {
				f.focus((f.active - 1 + len(f.fields)) % len(f.fields))
			}
			return AskFormAction{}
		}
	}

	switch fld.kind {
	case fieldSelect, fieldBoolean:
		n := len(fld.options)
		if fld.kind == fieldBoolean {
			n = 2
		}
		switch key {
		case "up", "k", "left":
			if fld.selIdx > 0 {
				fld.selIdx--
			}
		case "down", "j", "right":
			if fld.selIdx < n-1 {
				fld.selIdx++
			}
		case "enter":
			f.saveActive()
			return AskFormAction{Submit: true, Answer: f.assemble()}
		}
		return AskFormAction{}

	case fieldMultiSelect:
		switch key {
		case "up", "k":
			if fld.selIdx > 0 {
				fld.selIdx--
			}
		case "down", "j":
			if fld.selIdx < len(fld.options)-1 {
				fld.selIdx++
			}
		case "space", " ", "x":
			fld.checked[fld.selIdx] = !fld.checked[fld.selIdx]
		case "enter":
			f.saveActive()
			return AskFormAction{Submit: true, Answer: f.assemble()}
		}
		return AskFormAction{}

	default:

		if key == "enter" && fld.kind != fieldTextarea {
			f.saveActive()
			return AskFormAction{Submit: true, Answer: f.assemble()}
		}
		if fld.kind == fieldNumber && isPrintableKey(km) && !isNumericKey(key) {
			return AskFormAction{}
		}
		f.ta, _ = f.ta.Update(msg)
		f.saveActive()
		return AskFormAction{}
	}
}

func (f *AskForm) assemble() string {
	if f.isForm {
		out := map[string]any{}
		for _, fld := range f.fields {
			key := fld.name
			if key == "" {
				key = fld.label
			}
			out[key] = fld.value()
		}
		b, err := json.Marshal(out)
		if err != nil {
			return ""
		}
		return string(b)
	}
	return f.fields[0].rawValue()
}

func (fld *askField) value() any {
	switch fld.kind {
	case fieldBoolean:
		return fld.selIdx == 1
	case fieldNumber:
		if n, err := strconv.ParseFloat(strings.TrimSpace(fld.text), 64); err == nil {
			return n
		}
		return strings.TrimSpace(fld.text)
	case fieldSelect:
		if fld.selIdx >= 0 && fld.selIdx < len(fld.options) {
			return fld.options[fld.selIdx]
		}
		return ""
	case fieldMultiSelect:
		return fld.picked()
	default:
		return fld.text
	}
}

func (fld *askField) rawValue() string {
	switch fld.kind {
	case fieldSelect:
		if fld.selIdx >= 0 && fld.selIdx < len(fld.options) {
			return fld.options[fld.selIdx]
		}
		return ""
	case fieldMultiSelect:
		return strings.Join(fld.picked(), ", ")
	case fieldBoolean:
		if fld.selIdx == 1 {
			return "yes"
		}
		return "no"
	default:
		return strings.TrimSpace(fld.text)
	}
}

func (fld *askField) picked() []string {
	var out []string
	for i, opt := range fld.options {
		if fld.checked[i] {
			out = append(out, opt)
		}
	}
	return out
}

func (f *AskForm) Card(width int) string {
	innerW := width - 7
	if innerW < 28 {
		innerW = 28
	}
	if innerW > 96 {
		innerW = 96
	}
	f.SetWidth(innerW)

	panel := lipgloss.Color(f.theme.BackgroundElement)
	f.bg = lipgloss.NewStyle().Background(panel)
	muted := f.bg.Foreground(lipgloss.Color(f.theme.TextMuted))

	title := f.bg.Foreground(lipgloss.Color(f.theme.Accent)).Bold(true).Render("?") +
		muted.Bold(true).Render("  QUESTION")
	divider := f.bg.Foreground(lipgloss.Color(f.theme.BorderSubtle)).Render(strings.Repeat("─", innerW))

	rows := []string{title, "", f.renderQuestion(innerW), divider, ""}
	if f.isForm {
		for i, fld := range f.fields {
			if i > 0 {
				rows = append(rows, "")
			}
			rows = append(rows, f.renderField(fld, i == f.active, innerW))
		}
	} else {
		rows = append(rows, f.renderField(f.fields[0], true, innerW))
	}
	rows = append(rows, "", f.footer(muted))

	for i := range rows {
		rows[i] = padLinesBg(rows[i], innerW, f.bg)
	}

	content := lipgloss.JoinVertical(lipgloss.Left, rows...)
	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color(f.theme.Accent)).
		BorderBackground(lipgloss.Color(f.theme.Background)).
		Background(panel).
		Padding(1, 2).
		Width(innerW).
		Render(content)
	return dropShadow(box, f.theme)
}

func padLinesBg(s string, w int, bg lipgloss.Style) string {
	lines := strings.Split(s, "\n")
	for i, ln := range lines {
		if d := w - lipgloss.Width(ln); d > 0 {
			lines[i] = ln + bg.Render(strings.Repeat(" ", d))
		}
	}
	return strings.Join(lines, "\n")
}

func dropShadow(box string, t *theme.Theme) string {
	sh := lipgloss.NewStyle().Foreground(lipgloss.Color(t.BorderSubtle)).Faint(true)
	lines := strings.Split(box, "\n")
	if len(lines) == 0 {
		return box
	}
	w := lipgloss.Width(lines[0])
	for i := range lines {
		if i == 0 {
			continue
		}
		lines[i] += sh.Render("░")
	}
	bottom := " " + sh.Render(strings.Repeat("░", w))
	return strings.Join(lines, "\n") + "\n" + bottom
}

const maxQuestionLines = 4

func (f *AskForm) renderQuestion(width int) string {
	muted := f.bg.Foreground(lipgloss.Color(f.theme.TextMuted))
	wrapped := strings.Split(f.bg.
		Foreground(lipgloss.Color(f.theme.Text)).Bold(true).
		Width(width).
		Render(orDash(f.question)), "\n")

	total := len(wrapped)
	f.qScrollable = total > maxQuestionLines
	if !f.qScrollable {
		f.qScroll = 0
	} else {

		if f.qScroll > total-maxQuestionLines {
			f.qScroll = total - maxQuestionLines
		}
		if f.qScroll < 0 {
			f.qScroll = 0
		}
	}

	end := total
	if f.qScrollable {
		end = f.qScroll + maxQuestionLines
	}
	var out []string
	for i := f.qScroll; i < end; i++ {
		out = append(out, wrapped[i])
	}
	if f.qScrollable {
		out = append(out, muted.Render(fmt.Sprintf("↕ lines %d–%d / %d · PgUp/PgDn",
			f.qScroll+1, end, total)))
	}
	return strings.Join(out, "\n")
}

func (f *AskForm) renderField(fld *askField, focused bool, width int) string {
	muted := f.bg.Foreground(lipgloss.Color(f.theme.TextMuted))
	label := ""
	if fld.label != "" {
		lab := muted
		if focused {
			lab = f.bg.Foreground(lipgloss.Color(f.theme.Text)).Bold(true)
		}
		label = lab.Render(fld.label) + "\n"
	}

	switch fld.kind {
	case fieldSelect:
		return label + f.renderChoices(fld, focused, false, width)
	case fieldMultiSelect:
		return label + f.renderChoices(fld, focused, true, width)
	case fieldBoolean:
		yn := &askField{kind: fieldSelect, options: []string{"No", "Yes"}, selIdx: fld.selIdx}
		return label + f.renderChoices(yn, focused, false, width)
	default:
		if focused {
			return label + f.editorView()
		}
		val := strings.TrimSpace(fld.text)
		if val == "" {
			val = muted.Render("(empty)")
		} else {
			val = f.bg.Foreground(lipgloss.Color(f.theme.Text)).Render(oneLine(val, width-2))
		}
		return label + "  " + val
	}
}

func (f *AskForm) renderChoices(fld *askField, focused, multi bool, width int) string {
	var lines []string
	for i, opt := range fld.options {
		onCursor := focused && i == fld.selIdx

		gutter := "  "
		if onCursor {
			gutter = "› "
		}
		box := "  "
		if multi {
			box = "[ ] "
			if fld.checked[i] {
				box = "[x] "
			}
		} else if i == fld.selIdx {
			box = "• "
		}
		row := gutter + box + opt

		switch {
		case onCursor:

			if pad := width - lipgloss.Width(row); pad > 0 {
				row += strings.Repeat(" ", pad)
			}
			lines = append(lines, lipgloss.NewStyle().
				Background(lipgloss.Color(f.theme.BorderActive)).
				Foreground(lipgloss.Color(f.theme.Text)).
				Bold(true).
				Render(row))
		case (multi && fld.checked[i]) || (!multi && i == fld.selIdx):
			lines = append(lines, f.bg.Foreground(lipgloss.Color(f.theme.Accent)).Bold(true).Render(row))
		default:
			lines = append(lines, f.bg.Foreground(lipgloss.Color(f.theme.Text)).Render(row))
		}
	}
	return strings.Join(lines, "\n")
}

func (f *AskForm) editorView() string {
	return f.bg.
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color(f.theme.BorderActive)).
		BorderBackground(lipgloss.Color(f.theme.BackgroundElement)).
		Render(f.ta.View())
}

func (f *AskForm) footer(muted lipgloss.Style) string {
	if f.submitting {
		return muted.Render("submitting …")
	}
	fld := f.fields[f.active]
	var hints []string
	switch fld.kind {
	case fieldSelect, fieldBoolean:
		hints = append(hints, "↑/↓ move", "enter select")
	case fieldMultiSelect:
		hints = append(hints, "↑/↓ move", "space toggle", "enter confirm")
	case fieldTextarea:
		hints = append(hints, "ctrl+d submit")
	default:
		hints = append(hints, "enter submit")
	}
	if len(f.fields) > 1 {
		hints = append([]string{"tab next"}, hints...)
		hints = append(hints, "ctrl+d submit")
	}
	hints = append(hints, "esc cancel")
	return muted.Render(strings.Join(hints, "   "))
}

func stringSlice(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, e := range arr {
		switch s := e.(type) {
		case string:
			out = append(out, s)
		default:
			out = append(out, fmt.Sprintf("%v", e))
		}
	}
	return out
}

func mapSlice(v any) []map[string]any {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(arr))
	for _, e := range arr {
		if m, ok := e.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func indexOf(ss []string, want string) int {
	for i, s := range ss {
		if s == want {
			return i
		}
	}
	return 0
}

func isNumericKey(k string) bool {
	if k == "." || k == "-" || k == "backspace" || k == "left" || k == "right" || k == "home" || k == "end" {
		return true
	}
	return len(k) == 1 && k[0] >= '0' && k[0] <= '9'
}

func isPrintableKey(km tea.KeyMsg) bool {
	return len(km.String()) == 1
}
