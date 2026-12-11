package tui

import (
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/tidert/tidert/clients/cli/internal/theme"
)

type ConnState int

const (
	ConnConnecting ConnState = iota
	ConnConnected
	ConnReconnecting
	ConnDisconnected
)

func (c ConnState) String() string {
	switch c {
	case ConnConnecting:
		return "connecting"
	case ConnConnected:
		return "connected"
	case ConnReconnecting:
		return "reconnecting"
	case ConnDisconnected:
		return "disconnected"
	}
	return "?"
}

type StatusBar struct {
	theme     *theme.Theme
	width     int
	bodyWidth int

	AppName   string
	Model     string
	Session   string
	Conn      ConnState
	UserEmail string
}

func NewStatusBar(t *theme.Theme) *StatusBar {
	return &StatusBar{theme: t, Conn: ConnConnecting}
}

func (s *StatusBar) SetWidth(w int) {
	if w < 20 {
		w = 20
	}
	s.width = w
	bw := w - computeSidebarWidth(w) - bodySidebarGap
	if bw < 10 {
		bw = 10
	}
	s.bodyWidth = bw
}

func (s *StatusBar) View() string {
	if s.width == 0 {
		s.width = 80
	}
	bw := s.bodyWidth
	if bw <= 0 || bw > s.width {
		bw = s.width
	}
	conn := s.renderConnDot()
	model := s.modelSegment()

	gapA := bw - lipgloss.Width(conn) - plainWidth(s.Model, "model ")
	if gapA < 1 {
		gapA = 1
	}

	bar := lipgloss.NewStyle().
		Foreground(lipgloss.Color(s.theme.BorderSubtle)).
		Background(lipgloss.Color(s.theme.BackgroundElement)).
		Render("┃")
	chatZone := conn + strings.Repeat(" ", gapA) + model
	content := chatZone + strings.Repeat(" ", bodySidebarGap) + bar

	return lipgloss.NewStyle().
		Background(lipgloss.Color(s.theme.BackgroundElement)).
		Foreground(lipgloss.Color(s.theme.Text)).
		Width(s.width).
		MaxWidth(s.width).
		Render(content)
}

func plainWidth(value, prefix string) int {
	if value == "" {
		return 0
	}
	return lipgloss.Width(prefix + value)
}

func (s *StatusBar) modelSegment() string {
	if s.Model == "" {
		return ""
	}
	return lipgloss.NewStyle().Foreground(lipgloss.Color(s.theme.TextMuted)).Render("model ") +
		lipgloss.NewStyle().Foreground(lipgloss.Color(s.theme.Secondary)).Render(s.Model)
}

func (s *StatusBar) renderConnDot() string {

	var dot, col, label string
	switch s.Conn {
	case ConnConnected:
		dot, col = "●", s.theme.Success
	case ConnConnecting:
		dot, col, label = "◌", s.theme.Warning, " connecting…"
	case ConnReconnecting:
		dot, col, label = "◌", s.theme.Warning, " reconnecting…"
	case ConnDisconnected:
		dot, col, label = "✗", s.theme.Error, " offline"
	default:
		dot, col = "?", s.theme.TextMuted
	}
	st := lipgloss.NewStyle().Foreground(lipgloss.Color(col))
	return st.Render(dot + label)
}

func shortID(id string) string {
	if len(id) <= 8 {
		return id
	}
	return id[len(id)-8:]
}
