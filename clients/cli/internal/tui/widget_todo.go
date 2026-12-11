package tui

import (
	"sort"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/tidert/tidert/clients/cli/internal/theme"
)

const sidebarTodoMax = 6

func todoDone(status string) bool {
	switch status {
	case "completed", "done", "ok", "success":
		return true
	}
	return false
}

func todoBucket(status string) int {
	switch status {
	case "in_progress", "running", "active":
		return 0
	case "blocked", "errored", "error", "failed", "cancelled":
		return 2
	case "completed", "done", "ok", "success":
		return 3
	default:
		return 1
	}
}

func pickSidebarTodos(todos []todoItem, max int) (shown []todoItem, doneCount, hidden int) {
	if max <= 0 {
		return nil, 0, len(todos)
	}
	active := make([]todoItem, 0, len(todos))
	done := make([]todoItem, 0, len(todos))
	for _, td := range todos {
		if todoDone(td.Status) {
			done = append(done, td)
		} else {
			active = append(active, td)
		}
	}
	doneCount = len(done)
	sort.SliceStable(active, func(i, j int) bool {
		return todoBucket(active[i].Status) < todoBucket(active[j].Status)
	})
	shown = active
	if len(shown) > max {
		shown = shown[:max]
	} else if fill := max - len(shown); fill > 0 && len(done) > 0 {
		tail := done
		if len(tail) > fill {
			tail = tail[len(tail)-fill:]
		}
		shown = append(shown, tail...)
	}
	hidden = len(todos) - len(shown)
	return shown, doneCount, hidden
}

type todoItem struct {
	ID     string
	Text   string
	Status string
}

func todoGlyph(status string, t *theme.Theme) (glyph, color string) {
	switch status {
	case "in_progress", "running", "active":
		return "◔", t.Accent
	case "completed", "done", "ok", "success":
		return "☑", t.Success
	case "blocked", "errored", "error", "failed", "cancelled":
		return "☒", t.Error
	default:
		return "☐", t.TextMuted
	}
}

func renderTodoLines(todos []todoItem, t *theme.Theme, width int) string {
	base := lipgloss.NewStyle().Background(lipgloss.Color(t.BackgroundPanel))
	var b strings.Builder
	for i, td := range todos {
		if i > 0 {
			b.WriteByte('\n')
		}
		g, c := todoGlyph(td.Status, t)
		glyph := base.Foreground(lipgloss.Color(c)).Render(g)
		txt := base.Foreground(lipgloss.Color(t.Text))
		switch td.Status {
		case "completed", "done", "ok", "success":
			txt = txt.Faint(true).Strikethrough(true)
		case "in_progress", "running", "active":
			txt = txt.Bold(true)
		case "blocked", "errored", "error", "failed", "cancelled":
			txt = base.Foreground(lipgloss.Color(t.Error))
		default:
			txt = txt.Faint(true)
		}
		label := td.Text
		if width > 2 && lipgloss.Width(label) > width-2 {
			label = truncate(label, width-2)
		}
		b.WriteString(glyph + base.Render(" ") + txt.Render(label))
	}
	return b.String()
}
