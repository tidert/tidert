package tui

import (
	"context"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/fluxrt/fluxrt/clients/cli/internal/client"
	"github.com/fluxrt/fluxrt/clients/cli/internal/theme"
)

type Screen int

const (
	ScreenChat Screen = iota
	ScreenSessions
	ScreenApps
)

type Model struct {
	client *client.Client
	theme  *theme.Theme
	keymap Keymap
	appID  string
	creds  *client.Credentials

	width  int
	height int

	screen    Screen
	statusBar *StatusBar
	chat      *ChatScreen

	err error
}

type Options struct {
	Client      *client.Client
	Theme       *theme.Theme
	AppID       string
	AppName     string
	Credentials *client.Credentials

	ResumeSessionID string

	Workdir string
}

func New(opts Options) *Model {
	th := opts.Theme
	if th == nil {
		th = theme.Default()
	}
	statusBar := NewStatusBar(th)
	statusBar.AppName = opts.AppName
	if opts.AppName == "" {
		statusBar.AppName = opts.AppID
	}
	statusBar.Conn = ConnConnecting
	if opts.Credentials != nil {
		statusBar.UserEmail = opts.Credentials.Email
	}
	m := &Model{
		client:    opts.Client,
		theme:     th,
		keymap:    DefaultKeymap(),
		appID:     opts.AppID,
		creds:     opts.Credentials,
		screen:    ScreenChat,
		statusBar: statusBar,
	}
	m.chat = NewChatScreen(opts.Client, opts.AppID, m)
	m.chat.resumeSessionID = opts.ResumeSessionID
	m.chat.reqWorkdir = opts.Workdir
	return m
}

func (m *Model) Init() tea.Cmd {
	return tea.Batch(m.probeConn(), m.chat.Bootstrap(), m.chat.FetchModel(), m.chat.FetchModes(), m.chat.FetchAppInfo())
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.statusBar.SetWidth(msg.Width)

		sbH := lipgloss.Height(m.statusBar.View())
		if sbH < 1 {
			sbH = 1
		}
		bodyH := msg.Height - sbH
		if bodyH < 1 {
			bodyH = 1
		}
		m.chat.SetSize(msg.Width, bodyH)
		return m, nil

	case tea.KeyMsg:
		if key.Matches(msg, m.keymap.Quit) {
			return m, tea.Quit
		}

		if key.Matches(msg, m.keymap.Commands) && m.screen == ScreenChat {
			if cmd := m.chat.OpenCommandPalette(); cmd != nil {
				return m, cmd
			}
		}
		if m.screen == ScreenChat {
			switch {
			case key.Matches(msg, m.keymap.Sessions):
				if cmd := m.chat.OpenPicker("sessions"); cmd != nil {
					return m, cmd
				}
			case key.Matches(msg, m.keymap.Apps):
				if cmd := m.chat.OpenPicker("apps"); cmd != nil {
					return m, cmd
				}
			}
		}

	case connStatusMsg:
		m.statusBar.Conn = msg.state
		if msg.err != nil {
			m.err = msg.err
		}
		return m, nil
	}

	var cmd tea.Cmd
	switch m.screen {
	case ScreenChat:
		cmd = m.chat.Update(msg)

		m.statusBar.AppName = m.chat.AppName()
		m.statusBar.Session = m.chat.SessionID()
		m.statusBar.Model = m.chat.Model()

		switch m.chat.ConnState() {
		case client.ConnStateConnected:
			m.statusBar.Conn = ConnConnected
		case client.ConnStateReconnecting:
			m.statusBar.Conn = ConnReconnecting
		case client.ConnStateDisconnected:
			m.statusBar.Conn = ConnDisconnected
		default:
			m.statusBar.Conn = ConnConnecting
		}
	}
	return m, cmd
}

func (m *Model) View() tea.View {
	view := tea.NewView("")
	view.AltScreen = true

	view.MouseMode = tea.MouseModeCellMotion
	if m.width == 0 {
		return view
	}
	statusbar := m.statusBar.View()
	statusbarHeight := lipgloss.Height(statusbar)

	bodyHeight := m.height - statusbarHeight
	if bodyHeight < 1 {
		bodyHeight = 1
	}

	var body string
	switch m.screen {
	case ScreenChat:
		body = m.chat.View()
	default:
		body = m.placeholderBody()
	}

	framed := lipgloss.NewStyle().
		Width(m.width).
		Height(bodyHeight).
		Foreground(lipgloss.Color(m.theme.Text)).
		Render(body)

	view.Content = lipgloss.JoinVertical(lipgloss.Left, framed, statusbar)
	return view
}

type connStatusMsg struct {
	state ConnState
	err   error
}

func (m *Model) probeConn() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := m.client.Ping(ctx); err != nil {
			return connStatusMsg{state: ConnDisconnected, err: err}
		}
		return connStatusMsg{state: ConnConnected}
	}
}

func (m *Model) placeholderBody() string {
	hint := lipgloss.NewStyle().
		Foreground(lipgloss.Color(m.theme.TextMuted)).
		Padding(2, 4).
		Render("(screen not yet implemented — press Ctrl+Q to quit)")
	return hint
}
