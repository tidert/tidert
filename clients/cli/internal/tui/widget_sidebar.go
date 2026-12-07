package tui

import (
	"fmt"
	"os"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/fluxrt/fluxrt/clients/cli/internal/theme"
)

type Sidebar struct {
	theme  *theme.Theme
	width  int
	height int
}

type SidebarStats struct {
	AppName string

	Workdir string

	Phase       string
	PendingTurn bool

	Todos []todoItem

	SpinFrame int

	Approval string

	SubAgents []SubAgentView

	Mode string

	Version string
}

type SubAgentView struct {
	Kind     string
	Finished []TimelineEntry
	Running  []TimelineEntry
	Settling []TimelineEntry
	Hidden   int
}

func NewSidebar(t *theme.Theme) *Sidebar {
	return &Sidebar{theme: t}
}

func (s *Sidebar) SetSize(w, h int) {
	if w < 10 {
		w = 10
	}
	if h < 3 {
		h = 3
	}
	s.width = w
	s.height = h
}

func (s *Sidebar) Width() int { return s.width }

func (s *Sidebar) View(stats SidebarStats) string {
	if s.width == 0 || s.height == 0 {
		return ""
	}
	contentW := s.width - 3
	if contentW < 8 {
		contentW = 8
	}

	var top []string
	top = append(top, s.renderTurnStatus(stats, contentW))
	if td := s.renderTodoSection(stats, contentW); td != "" {
		top = append(top, "", td)
	}
	if act := s.renderActivity(stats, contentW); act != "" {
		top = append(top, "", act)
	}

	footer := s.renderAppFooter(stats, contentW)
	lines := strings.Split(lipgloss.JoinVertical(lipgloss.Left, top...), "\n")
	target := s.height - lipgloss.Height(footer)
	for len(lines) < target {
		lines = append(lines, "")
	}
	lines = append(lines, strings.Split(footer, "\n")...)
	body := strings.Join(lines, "\n")

	return lipgloss.NewStyle().
		Width(s.width).
		Height(s.height).
		MaxHeight(s.height).
		BorderStyle(lipgloss.ThickBorder()).
		BorderLeft(true).
		BorderForeground(lipgloss.Color(s.theme.BorderSubtle)).
		Padding(0, 1).
		Render(body)
}

func (s *Sidebar) renderAppFooter(stats SidebarStats, contentW int) string {
	name := stats.AppName
	if name == "" {
		name = "(no app)"
	}
	if stats.Version != "" {
		v := stats.Version
		if !strings.HasPrefix(v, "v") {
			v = "v" + v
		}
		name += " " + v
	}
	if stats.Mode != "" {
		name += " (" + stats.Mode + ")"
	}
	title := lipgloss.NewStyle().
		Foreground(lipgloss.Color(s.theme.Primary)).
		Bold(true).
		Render(truncate(name, contentW))
	rows := []string{title}
	if wd := collapseHome(stats.Workdir); wd != "" {
		rows = append(rows, lipgloss.NewStyle().
			Foreground(lipgloss.Color(s.theme.TextMuted)).
			Render(truncate(wd, contentW)))
	}
	return lipgloss.JoinVertical(lipgloss.Left, rows...)
}

func collapseHome(path string) string {
	if path == "" {
		return ""
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" && strings.HasPrefix(path, home) {
		return "~" + path[len(home):]
	}
	return path
}

func (s *Sidebar) sectionHeader(label, right string, contentW int) string {
	bar := lipgloss.NewStyle().Foreground(lipgloss.Color(s.theme.Primary)).Bold(true).Render("▌ ")
	lbl := lipgloss.NewStyle().Foreground(lipgloss.Color(s.theme.TextMuted)).Bold(true).
		Render(strings.ToUpper(label))
	left := bar + lbl
	if right == "" {
		return left
	}
	gap := contentW - lipgloss.Width("▌ ") - lipgloss.Width(label) - lipgloss.Width(right)
	if gap < 1 {
		gap = 1
	}
	return left + strings.Repeat(" ", gap) + right
}

func (s *Sidebar) renderTurnStatus(stats SidebarStats, contentW int) string {

	phase, phaseColor := "idle", s.theme.TextMuted
	if stats.PendingTurn {
		phase, phaseColor = stats.Phase, s.phaseColor(stats.Phase)
		if phase == "" {
			phase, phaseColor = "running", s.phaseColor("running")
		}
	}
	badge := lipgloss.NewStyle().Foreground(lipgloss.Color(phaseColor)).Bold(true).Render("[" + phase + "]")

	lines := []string{s.sectionHeader("turn", badge, contentW)}

	if stats.Approval != "" {
		lines = append(lines, "", lipgloss.NewStyle().Foreground(lipgloss.Color(s.theme.Warning)).Bold(true).
			Render(truncate("⏸ "+stats.Approval, contentW)))
	}
	return lipgloss.JoinVertical(lipgloss.Left, lines...)
}

func (s *Sidebar) renderActivity(stats SidebarStats, contentW int) string {
	if len(stats.SubAgents) == 0 {
		return ""
	}
	faint := lipgloss.NewStyle().Foreground(lipgloss.Color(s.theme.TextMuted)).Faint(true)

	lines := []string{s.sectionHeader("activity", "", contentW), ""}
	for _, sa := range stats.SubAgents {
		cStr := agentColorFor(sa.Kind, s.theme)
		agentStyle := lipgloss.NewStyle().Foreground(lipgloss.Color(cStr)).Bold(true)
		labelStyle := lipgloss.NewStyle().Foreground(lipgloss.Color(s.theme.Secondary))

		header := agentStyle.Render(spinnerGlyph(stats.SpinFrame)) +
			labelStyle.Render(" Agent ") +
			agentStyle.Render(truncate(sa.Kind, contentW-20))
		if n := sa.Hidden + len(sa.Finished) + len(sa.Running); n > 0 {
			header += faint.Render(fmt.Sprintf(" · %d tools", n))
		}
		lines = append(lines, header)
		for _, tl := range sa.Settling {
			lines = append(lines, s.settledRow("  ╰ ", tl, contentW-4))
		}
		lines = s.appendRunning(lines, sa.Running, cStr, "  ╰ ", stats.SpinFrame, contentW)
	}

	return lipgloss.JoinVertical(lipgloss.Left, lines...)
}

func (s *Sidebar) renderTodoSection(stats SidebarStats, contentW int) string {
	if len(stats.Todos) == 0 {
		return ""
	}

	shown, done, hidden := pickSidebarTodos(stats.Todos, sidebarTodoMax)
	badge := fmt.Sprintf("%d/%d", done, len(stats.Todos))
	lines := []string{s.sectionHeader("tasks", badge, contentW), ""}
	for _, td := range shown {
		g, c := todoGlyph(td.Status, s.theme)
		glyph := lipgloss.NewStyle().Foreground(lipgloss.Color(c)).Render(g)
		txt := lipgloss.NewStyle().Foreground(lipgloss.Color(s.theme.Text))
		switch td.Status {
		case "completed", "done", "ok", "success":
			txt = txt.Faint(true).Strikethrough(true)
		case "blocked", "errored", "error", "failed", "cancelled":
			txt = lipgloss.NewStyle().Foreground(lipgloss.Color(s.theme.Error))
		case "in_progress", "running", "active":
			txt = txt.Bold(true)
		default:
			txt = txt.Faint(true)
		}
		lines = append(lines, glyph+" "+txt.Render(truncate(td.Text, contentW-2)))
	}
	if hidden > 0 {
		more := lipgloss.NewStyle().Foreground(lipgloss.Color(s.theme.TextMuted)).Faint(true)
		lines = append(lines, more.Render(fmt.Sprintf("  +%d more", hidden)))
	}
	return lipgloss.JoinVertical(lipgloss.Left, lines...)
}

func (s *Sidebar) appendRunning(lines []string, running []TimelineEntry, spinColor, prefix string, spin, contentW int) []string {
	conn := lipgloss.NewStyle().Foreground(lipgloss.Color(s.theme.TextMuted)).Faint(true)
	spinStyle := lipgloss.NewStyle().Foreground(lipgloss.Color(spinColor))
	txt := lipgloss.NewStyle().Foreground(lipgloss.Color(s.theme.Text))
	w := contentW - len([]rune(prefix)) - 2

	start := 0
	if len(running) > subActivityRunMax {
		start = len(running) - subActivityRunMax
		lines = append(lines, conn.Render(prefix)+spinStyle.Render(spinnerGlyph(spin))+conn.Render(fmt.Sprintf(" … x%d", start)))
	}
	for i := start; i < len(running); i++ {
		rowTxt := txt
		if running[i].age < activityFadeTicks {
			rowTxt = conn
		}
		lines = append(lines, conn.Render(prefix)+spinStyle.Render(spinnerGlyph(spin))+rowTxt.Render(" "+truncate(running[i].Label, w)))
	}
	return lines
}

func (s *Sidebar) settledRow(prefix string, e TimelineEntry, w int) string {
	glyph, gc := "✓", s.theme.Success
	if !e.ok {
		glyph, gc = "✗", s.theme.Error
	}
	conn := lipgloss.NewStyle().Foreground(lipgloss.Color(s.theme.TextMuted)).Faint(true)
	g := lipgloss.NewStyle().Foreground(lipgloss.Color(gc)).Faint(true)
	return conn.Render(prefix) + g.Render(glyph) + conn.Render(" "+truncate(e.Label, w-2))
}

func (s *Sidebar) phaseColor(phase string) string {
	switch phase {
	case "thinking", "running":
		return s.theme.PhaseThinking
	case "tool_use", "dispatching":
		return s.theme.PhaseToolUse
	case "persisting", "loading":
		return s.theme.PhasePersisting
	case "done":
		return s.theme.PhaseDone
	}
	return s.theme.TextMuted
}

func truncate(s string, max int) string {
	if max <= 1 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}
