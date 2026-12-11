package tui

import (
	"fmt"
	"hash/fnv"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/tidert/tidert/clients/cli/internal/client"
	"github.com/tidert/tidert/clients/cli/internal/render"
	"github.com/tidert/tidert/clients/cli/internal/theme"
)

type Messages struct {
	theme    *theme.Theme
	vp       viewport.Model
	messages []client.Message
	width    int

	committed string

	renderCache map[string]string

	expanded map[string]bool
	chipAt   map[int]string

	selIdx   int
	msgStart []int

	stream      string
	streamDirty bool
	detached    bool

	streamTools string

	think string

	streamThrottle int

	streamRendered string
	streamRenderAt time.Time
	streamDur      time.Duration
	streamWidth    int

	spinFrame int
}

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func (m *Messages) SpinFrame() int { return m.spinFrame }

func spinnerGlyph(frame int) string {
	return spinnerFrames[((frame%len(spinnerFrames))+len(spinnerFrames))%len(spinnerFrames)]
}

func NewMessages(t *theme.Theme) *Messages {
	vp := viewport.New()
	vp.SetWidth(80)
	vp.SetHeight(20)

	vp.FillHeight = true
	return &Messages{theme: t, vp: vp, expanded: map[string]bool{}, chipAt: map[int]string{}, selIdx: -1}
}

func (m *Messages) SetSize(w, h int) {
	if w < 20 {
		w = 20
	}
	if h < 3 {
		h = 3
	}
	m.width = w
	m.vp.SetWidth(w)
	m.vp.SetHeight(h)
	m.rebuild()
}

func (m *Messages) SetMessages(msgs []client.Message) {
	if len(msgs) == len(m.messages) && messagesEqual(msgs, m.messages) {
		return
	}
	m.messages = append([]client.Message(nil), msgs...)
	m.selIdx = -1
	m.rebuild()
	if !m.detached {
		m.vp.GotoBottom()
	}
}

func (m *Messages) Rebuild() {
	m.renderCache = nil
	m.rebuild()
}

func isChipRole(role string) bool { return role == "tool" || role == "agent" }

func (m *Messages) rebuild() {
	if m.width == 0 {
		return
	}
	contentWidth := m.contentWidth()
	m.chipAt = map[int]string{}
	m.msgStart = m.msgStart[:0]

	prev := m.renderCache
	next := make(map[string]string, len(m.messages))
	var b strings.Builder
	line := 0
	for i, msg := range m.messages {

		if i > 0 && !(isChipRole(msg.Role) && isChipRole(m.messages[i-1].Role)) {
			b.WriteByte('\n')
			line++
		}
		m.msgStart = append(m.msgStart, line)

		sel := i == m.selIdx
		key, cacheable := blockCacheKey(msg, contentWidth, sel, m.expanded[msg.CallID])
		var block string
		if cacheable {
			if hit, ok := prev[key]; ok {
				block = hit
			} else {
				block = m.produceBlock(msg, contentWidth, sel)
			}
			next[key] = block
		} else {
			block = m.produceBlock(msg, contentWidth, sel)
		}
		if (msg.Role == "tool" || msg.Role == "agent") && msg.CallID != "" {

			for j := 0; j < strings.Count(block, "\n"); j++ {
				m.chipAt[line+j] = msg.CallID
			}
		}
		line += strings.Count(block, "\n")
		b.WriteString(block)
	}
	m.committed = b.String()
	m.renderCache = next
	m.refresh()
}

func (m *Messages) produceBlock(msg client.Message, contentWidth int, sel bool) string {
	bw := contentWidth
	if sel {

		if bw -= 2; bw < 12 {
			bw = 12
		}
	}
	block := m.renderOne(msg, bw)
	if sel {
		block = m.selGutter(block)
	}
	return block
}

func blockCacheKey(msg client.Message, width int, sel, expanded bool) (string, bool) {
	if (msg.Role == "tool" || msg.Role == "agent") && !terminalChipStatus(msg.Status) {
		return "", false
	}
	h := fnv.New64a()
	writeKey := func(parts ...string) {
		for _, p := range parts {
			_, _ = h.Write([]byte(p))
			_, _ = h.Write([]byte{0})
		}
	}
	writeKey(
		msg.Role, msg.Content, msg.Status, msg.CallID,
		msg.ToolArg, msg.ToolOutput, msg.ToolDiff,
		strconv.FormatInt(msg.DurationMs, 10),
		strconv.Itoa(width),
		strconv.FormatBool(sel), strconv.FormatBool(expanded),
	)
	return strconv.FormatUint(h.Sum64(), 36), true
}

func terminalChipStatus(status string) bool {
	switch status {
	case "completed", "done", "ok", "success", "errored", "error", "failed", "cancelled", "ended":
		return true
	default:
		return false
	}
}

func (m *Messages) contentWidth() int {
	w := m.width - 2
	if w < 20 {
		w = 20
	}
	return w
}

func (m *Messages) refresh() {
	if m.width == 0 {
		return
	}
	content := m.committed
	if m.think != "" {
		content += m.renderThinking(m.think)
	}
	if m.stream != "" {
		content += m.renderStreaming(m.stream, m.contentWidth())
	}
	if m.streamTools != "" {
		content += m.streamTools
	}
	m.vp.SetContent(content)
}

func (m *Messages) SetThinking(text string) {
	if text == m.think {
		return
	}
	m.think = text
	m.refresh()
	if !m.detached {
		m.vp.GotoBottom()
	}
}

func (m *Messages) renderThinking(text string) string {
	if strings.Trim(text, "\n") == "" {
		return ""
	}
	faint := lipgloss.NewStyle().Foreground(lipgloss.Color(m.theme.TextMuted)).Faint(true)
	return "\n" + faint.Render("💭 Thinking…") + "\n"
}

func (m *Messages) SetStreamingTools(s string) {
	if s == m.streamTools {
		return
	}
	m.streamTools = s
	m.refresh()
	if !m.detached {
		m.vp.GotoBottom()
	}
}

func (m *Messages) SetStreaming(text string) {
	if text == m.stream {
		return
	}
	m.stream = text
	if text == "" {

		m.streamDirty = false
		m.streamThrottle = 0
		m.streamRendered = ""
		m.streamDur = 0
		m.refresh()
		if !m.detached {
			m.vp.GotoBottom()
		}
		return
	}

	m.streamDirty = true
}

func (m *Messages) renderStreaming(text string, width int) string {

	if m.streamRendered != "" && width == m.streamWidth {
		cooldown := minStreamCooldown
		if c := streamCostFactor * m.streamDur; c > cooldown {
			cooldown = c
		}
		if cooldown > maxStreamCooldown {
			cooldown = maxStreamCooldown
		}
		if time.Since(m.streamRenderAt) < cooldown {
			return m.streamRendered
		}
	}
	start := time.Now()
	body := strings.Trim(render.Markdown(strings.Trim(text, "\n"), width-6, m.theme, agentReplyBg), "\n")
	m.streamDur = time.Since(start)

	out := "\n" + m.agentBlock(body) + "\n"
	m.streamRendered = out
	m.streamRenderAt = start
	m.streamWidth = width
	return out
}

func (m *Messages) renderOne(msg client.Message, width int) string {
	switch msg.Role {
	case "user":
		return m.renderUser(msg, width)
	case "assistant":
		return m.renderAssistant(msg, width)
	case "system":
		return m.renderSystem(msg, width)
	case "tool":
		return m.renderTool(msg, width)
	case "agent":
		return m.renderAgent(msg, width)
	case "todo":
		return m.renderTodo(msg, width)
	case "compaction":
		return m.renderCompaction(msg, width)
	case "error":
		return m.renderError(msg, width)
	}

	return lipgloss.NewStyle().Foreground(lipgloss.Color(m.theme.TextMuted)).Render(msg.Content) + "\n"
}

func (m *Messages) renderUser(msg client.Message, _ int) string {

	w := m.width
	if w < 16 {
		w = 16
	}
	return lipgloss.NewStyle().
		Background(lipgloss.Color(m.theme.BackgroundPanel)).
		Foreground(lipgloss.Color(m.theme.Text)).
		Border(lipgloss.ThickBorder(), false, true, false, false).
		BorderForeground(lipgloss.Color(m.theme.Secondary)).
		BorderBackground(lipgloss.Color(m.theme.BackgroundPanel)).
		Padding(1, 2).
		Width(w).
		Align(lipgloss.Right).
		Render(msg.Content) + "\n"
}

func (m *Messages) renderAssistant(msg client.Message, width int) string {
	body := strings.Trim(render.Markdown(msg.Content, width-6, m.theme, agentReplyBg), "\n")
	out := m.agentBlock(body) + "\n"

	if msg.Reasoning != "" {
		out = m.renderThoughtCollapsed() + out
	}
	return out
}

func (m *Messages) renderThoughtCollapsed() string {
	faint := lipgloss.NewStyle().Foreground(lipgloss.Color(m.theme.TextMuted)).Faint(true)
	return faint.Render("  💭 thought") + "\n"
}

const agentReplyBg = "#101010"

func (m *Messages) agentBlock(body string) string {
	w := m.width
	if w < 16 {
		w = 16
	}

	return lipgloss.NewStyle().
		Background(lipgloss.Color(agentReplyBg)).
		Foreground(lipgloss.Color(m.theme.Text)).
		Border(lipgloss.ThickBorder(), false, false, false, true).
		BorderForeground(lipgloss.Color(m.theme.Primary)).
		BorderBackground(lipgloss.Color(agentReplyBg)).
		Padding(1, 2).
		Width(w).
		Render(body)
}

func (m *Messages) renderSystem(msg client.Message, width int) string {
	style := lipgloss.NewStyle().
		Foreground(lipgloss.Color(m.theme.TextMuted)).
		Italic(true)

	text := style.Render(truncate("— "+msg.Content+" —", width))
	return lipgloss.PlaceHorizontal(width, lipgloss.Center, text) + "\n"
}

func (m *Messages) renderCompaction(msg client.Message, width int) string {
	left := lipgloss.NewStyle().
		Foreground(lipgloss.Color(m.theme.Secondary)).Faint(true).
		Render("⟢ " + msg.Content)
	right := ""
	if msg.ToolArg != "" {
		right = lipgloss.NewStyle().
			Foreground(lipgloss.Color(m.theme.TextMuted)).Faint(true).
			Render(msg.ToolArg)
	}
	gap := width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		gap = 1
	}
	return left + strings.Repeat(" ", gap) + right + "\n"
}

func toolVerb(action string) string {
	switch action {
	case "run", "bash", "exec", "shell":
		return "$"
	case "write":
		return "Wrote"
	case "edit", "multi_edit":
		return "Edit"
	case "read":
		return "Read"
	case "glob":
		return "Search"
	case "grep":
		return "Grep"
	case "search":

		return "Search"
	case "fetch":
		return "Fetch"
	case "ls", "list":
		return "List"
	case "background_run":
		return "Background"
	case "run_parallel":

		return ""
	case "agent":
		return "Agent"
	default:
		return action
	}
}

func (m *Messages) renderTool(msg client.Message, width int) string {

	icon, col := spinnerGlyph(m.spinFrame), m.theme.Primary
	suffix := runningSuffix(msg.TsUnixNano)
	switch msg.Status {
	case "awaiting", "awaiting_approval":

		icon, col = "⏸", m.theme.Warning
		suffix = " · awaiting approval"
	case "completed", "done", "ok", "success":
		icon, col = "✓", m.theme.Success
		if d := formatDuration(msg.DurationMs); d != "" {
			suffix = " · " + d
		} else {
			suffix = ""
		}
	case "errored", "error", "failed":
		icon, col = "✗", m.theme.Error
		suffix = " · failed"
	case "ended":
		icon, col = "·", m.theme.TextMuted
		suffix = " · ended"
	}
	action := stripModulePrefix(msg.Content)

	hasDiff := msg.ToolDiff != ""
	hasOutput := hasDiff || msg.ToolOutput != ""
	expanded := m.expanded[msg.CallID]
	diffStat := ""
	if hasDiff {
		diffStat = render.DiffStat(msg.ToolDiff)
	}

	base := lipgloss.NewStyle().Background(lipgloss.Color(m.theme.BackgroundPanel))
	muted := base.Foreground(lipgloss.Color(m.theme.TextMuted))

	argStyle := base.Foreground(lipgloss.Color(m.theme.Secondary)).Faint(true)

	metaStyle := muted.Faint(true)
	linesStyle := metaStyle.Italic(true)
	caretStyle := base.Foreground(lipgloss.Color(m.theme.Primary))

	head := icon
	if v := toolVerb(action); v != "" {
		head += " " + v
	}

	hint := ""
	if hasOutput && !expanded {
		switch {
		case hasDiff && diffStat != "":
			hint = diffStat
		case action == "read":
			hint = outputLineHint(msg.ToolOutput)
		}
	}
	caret := ""
	if hasOutput {
		caret = " ▸"
		if expanded {
			caret = " ▾"
		}
	}

	arg := msg.ToolArg
	if arg != "" {
		hintW := 0
		if hint != "" {
			hintW = lipgloss.Width("  · " + hint)
		}
		budget := (m.width - 3) - lipgloss.Width(head) - 1 - lipgloss.Width(suffix) - hintW - lipgloss.Width(caret)
		if budget < 1 {
			arg = ""
		} else if lipgloss.Width(arg) > budget {
			arg = truncate(arg, budget)
		}
	}

	styled := base.Foreground(lipgloss.Color(col)).Render(head)
	if arg != "" {
		styled += argStyle.Render(" " + arg)
	}
	styled += metaStyle.Render(suffix)
	if hint != "" {
		styled += metaStyle.Render("  · ") + linesStyle.Render(hint)
	}
	if caret != "" {
		styled += caretStyle.Render(caret)
	}
	out := styled
	if hasOutput && expanded {
		if hasDiff {
			out += "\n" + m.renderDiffPreview(msg.ToolDiff, width)
		} else {
			out += "\n" + m.renderToolPreview(msg.ToolOutput)
		}
	}

	return m.chipBlock(out, col) + "\n"
}

func (m *Messages) renderAgent(msg client.Message, width int) string {

	icon, col := spinnerGlyph(m.spinFrame), m.theme.Accent
	suffix := runningSuffix(msg.TsUnixNano)
	switch msg.Status {
	case "completed", "done", "ok", "success":
		icon, col = "✓", m.theme.Success
		if d := formatDuration(msg.DurationMs); d != "" {
			suffix = " · " + d
		} else {
			suffix = ""
		}
	case "errored", "error", "failed", "cancelled":
		icon, col = "✗", m.theme.Error
		st := msg.Status
		if st == "" {
			st = "failed"
		}
		suffix = " · " + st
	case "ended":
		icon, col = "◇", m.theme.TextMuted
		suffix = " · ended"
	}

	if msg.ToolCount > 0 {
		suffix += fmt.Sprintf(" · %d tools", msg.ToolCount)
	}

	base := lipgloss.NewStyle().Background(lipgloss.Color(m.theme.BackgroundPanel))
	muted := base.Foreground(lipgloss.Color(m.theme.TextMuted))
	metaStyle := muted.Faint(true)
	linesStyle := metaStyle.Italic(true)
	caretStyle := base.Foreground(lipgloss.Color(m.theme.Primary))

	hasOutput := msg.ToolOutput != ""
	expanded := m.expanded[msg.CallID]

	hint := ""
	if hasOutput && !expanded {
		hint = outputLineHint(msg.ToolOutput)
	}
	caret := ""
	if hasOutput {
		caret = " ▸"
		if expanded {
			caret = " ▾"
		}
	}

	task := msg.ToolArg
	if task != "" {
		hintW := 0
		if hint != "" {
			hintW = lipgloss.Width("  · " + hint)
		}
		budget := (m.width - 3) - lipgloss.Width(icon+" agent "+msg.Content+"  ") - lipgloss.Width(suffix) - hintW - lipgloss.Width(caret)
		if budget < 1 {
			task = ""
		} else if lipgloss.Width(task) > budget {
			task = truncate(task, budget)
		}
	}

	nameStyle := base.Foreground(lipgloss.Color(agentColorFor(msg.Content, m.theme))).Bold(true)
	styled := base.Foreground(lipgloss.Color(col)).Render(icon) +
		muted.Render(" agent ") + nameStyle.Render(msg.Content)
	if task != "" {
		styled += muted.Render("  " + task)
	}
	styled += metaStyle.Render(suffix)
	if hint != "" {
		styled += metaStyle.Render("  · ") + linesStyle.Render(hint)
	}
	if caret != "" {
		styled += caretStyle.Render(caret)
	}
	out := styled
	if hasOutput && expanded {
		out += "\n" + m.renderAgentSummary(msg.ToolOutput, width)
	}
	return m.chipBlock(out, col) + "\n"
}

func (m *Messages) renderTodo(msg client.Message, width int) string {
	base := lipgloss.NewStyle().Background(lipgloss.Color(m.theme.BackgroundPanel))
	header := base.Foreground(lipgloss.Color(m.theme.Primary)).Bold(true).Render(msg.Content)
	body := header + "\n" + msg.ToolOutput
	return m.chipBlock(body, m.theme.Primary) + "\n"
}

func agentColorFor(kind string, t *theme.Theme) string {
	pal := []string{t.Secondary, t.Accent, t.Info, t.Warning, t.Success, t.Primary}
	h := 0
	for _, r := range kind {
		h = h*31 + int(r)
	}
	if h < 0 {
		h = -h
	}
	return pal[h%len(pal)]
}

func (m *Messages) renderAgentSummary(summary string, width int) string {
	return m.capLines(strings.Trim(render.Markdown(summary, width-6, m.theme, ""), "\n"))
}

func (m *Messages) chipBlock(content, borderColor string) string {

	w := m.width
	if w < 16 {
		w = 16
	}
	return lipgloss.NewStyle().
		Border(lipgloss.ThickBorder(), false, false, false, true).
		BorderForeground(lipgloss.Color(borderColor)).
		BorderBackground(lipgloss.Color(m.theme.Background)).
		Background(lipgloss.Color(m.theme.BackgroundPanel)).
		Foreground(lipgloss.Color(m.theme.Text)).
		Padding(0, 1).
		Width(w).
		Render(content)
}

func (m *Messages) StreamingToolLine(name string, frame int) string {
	base := lipgloss.NewStyle().Background(lipgloss.Color(m.theme.BackgroundPanel))
	meta := base.Foreground(lipgloss.Color(m.theme.TextMuted)).Faint(true)
	head := spinnerGlyph(frame)
	if v := toolVerb(stripModulePrefix(name)); v != "" {
		head += " " + v
	}
	styled := base.Foreground(lipgloss.Color(m.theme.Primary)).Render(head) + meta.Render(" …")
	return m.chipBlock(styled, m.theme.Primary)
}

func (m *Messages) capLines(s string) string {
	lines := strings.Split(s, "\n")
	if len(lines) <= toolPreviewLines {
		return s
	}
	lines = lines[:toolPreviewLines]
	return strings.Join(lines, "\n") + "\n" +
		lipgloss.NewStyle().Foreground(lipgloss.Color(m.theme.TextMuted)).Render("…")
}

func outputLineHint(out string) string {
	n := strings.Count(strings.TrimRight(out, "\n"), "\n") + 1
	if n == 1 {
		return "1 line"
	}
	return fmt.Sprintf("%d lines", n)
}

func (m *Messages) ToggleAt(row int) bool {
	if row < 0 {
		return false
	}
	callID := m.chipAt[m.vp.YOffset()+row]
	if callID == "" {
		return false
	}
	m.expanded[callID] = !m.expanded[callID]
	m.rebuild()
	return true
}

func (m *Messages) Width() int  { return m.width }
func (m *Messages) Height() int { return m.vp.Height() }

func (m *Messages) selGutter(block string) string {
	mark := lipgloss.NewStyle().Foreground(lipgloss.Color(m.theme.Accent)).Render("▎")
	var b strings.Builder
	for _, ln := range strings.Split(strings.TrimRight(block, "\n"), "\n") {
		b.WriteString(mark + " " + ln + "\n")
	}
	return b.String()
}

func (m *Messages) SelectNext() { m.moveSel(+1) }
func (m *Messages) SelectPrev() { m.moveSel(-1) }

func (m *Messages) moveSel(d int) {
	n := len(m.messages)
	if n == 0 {
		return
	}
	switch {
	case m.selIdx < 0 && d < 0:
		m.selIdx = n - 1
	case m.selIdx < 0:
		m.selIdx = 0
	default:
		m.selIdx += d
	}
	if m.selIdx < 0 {
		m.selIdx = 0
	}
	if m.selIdx >= n {
		m.selIdx = n - 1
	}
	m.rebuild()
	m.scrollToSel()
}

func (m *Messages) scrollToSel() {
	if m.selIdx < 0 || m.selIdx >= len(m.msgStart) {
		return
	}
	start := m.msgStart[m.selIdx]
	top := m.vp.YOffset()
	h := m.vp.Height()
	if start < top {
		m.vp.SetYOffset(start)
	} else if start >= top+h {
		m.vp.SetYOffset(start - h + 2)
	}
}

func (m *Messages) SelectIndex(i int) {
	if i < 0 || i >= len(m.messages) {
		m.ClearSelection()
		return
	}
	m.selIdx = i
	m.rebuild()
	m.scrollToSel()
}

func (m *Messages) ClearSelection() {
	if m.selIdx >= 0 {
		m.selIdx = -1
		m.rebuild()
	}
}

func (m *Messages) HasSelection() bool { return m.selIdx >= 0 }

func (m *Messages) Empty() bool { return len(m.messages) == 0 }

func (m *Messages) AtBottom() bool { return m.vp.AtBottom() }

func (m *Messages) GotoBottom() {
	m.selIdx = -1
	m.detached = false
	m.vp.GotoBottom()
}

func (m *Messages) BelowCount() int {
	bottom := m.vp.YOffset() + m.vp.Height()
	n := 0
	for _, start := range m.msgStart {
		if start >= bottom {
			n++
		}
	}
	return n
}

func (m *Messages) FinalizeRunning() {
	changed := false
	for i := range m.messages {
		r := m.messages[i].Role
		if isChipRole(r) && (m.messages[i].Status == "" || m.messages[i].Status == "running" || m.messages[i].Status == "pending") {
			m.messages[i].Status = "ended"
			changed = true
		}
	}
	if changed {
		m.rebuild()
	}
}

func (m *Messages) SelectedMessage() (client.Message, bool) {
	if m.selIdx < 0 || m.selIdx >= len(m.messages) {
		return client.Message{}, false
	}
	return m.messages[m.selIdx], true
}

func (m *Messages) SelectedContent() (string, bool) {
	if m.selIdx < 0 || m.selIdx >= len(m.messages) {
		return "", false
	}
	msg := m.messages[m.selIdx]
	if msg.Role == "tool" && msg.ToolOutput != "" {
		return msg.ToolOutput, true
	}
	return msg.Content, true
}

func (m *Messages) ToggleAllTools() {
	var ids []string
	anyCollapsed := false
	for _, msg := range m.messages {
		if (msg.Role == "tool" || msg.Role == "agent") && msg.CallID != "" && msg.ToolOutput != "" {
			ids = append(ids, msg.CallID)
			if !m.expanded[msg.CallID] {
				anyCollapsed = true
			}
		}
	}
	for _, id := range ids {
		m.expanded[id] = anyCollapsed
	}
	m.rebuild()
}

const toolPreviewLines = 10

func (m *Messages) renderToolPreview(output string) string {
	return m.capLines(strings.TrimRight(output, "\n"))
}

func (m *Messages) renderDiffPreview(unified string, width int) string {
	return m.capLines(render.Diff(unified, width-6, m.theme))
}

func stripModulePrefix(name string) string {
	if i := strings.LastIndex(name, "__"); i >= 0 && i+2 < len(name) {
		return name[i+2:]
	}
	if i := strings.LastIndex(name, "."); i >= 0 && i+1 < len(name) {
		return name[i+1:]
	}
	return name
}

func runningSuffix(tsNano int64) string {
	if tsNano <= 0 {
		return " · running…"
	}
	ms := time.Since(time.Unix(0, tsNano)).Milliseconds()
	if d := formatDuration(ms); d != "" {
		return " · " + d
	}
	return " · running…"
}

const streamRenderEveryTicks = 3

const (
	minStreamCooldown = 300 * time.Millisecond
	maxStreamCooldown = 1200 * time.Millisecond
	streamCostFactor  = 4
)

func (m *Messages) RefreshRunning() {
	run := m.HasRunning()
	if run {
		m.spinFrame++
	}

	if !run && !m.streamDirty {
		return
	}

	if !run && m.streamDirty {
		if m.streamThrottle > 0 {
			m.streamThrottle--
			return
		}
		m.streamThrottle = streamRenderEveryTicks - 1
	}
	m.streamDirty = false
	if run {
		m.rebuild()
	} else {
		m.refresh()
	}

	if !m.detached {
		m.vp.GotoBottom()
	}
}

func (m *Messages) HasRunning() bool {
	for i := range m.messages {
		r := m.messages[i].Role
		if r != "tool" && r != "agent" {
			continue
		}
		switch m.messages[i].Status {
		case "completed", "done", "ok", "success", "errored", "error", "failed", "cancelled", "ended":
		default:
			return true
		}
	}
	return false
}

func humanizeTokens(n int) string {
	switch {
	case n <= 0:
		return "0"
	case n < 1000:
		return strconv.Itoa(n)
	case n < 1_000_000:
		return trimUnitDecimal(float64(n)/1000) + "k"
	default:
		return trimUnitDecimal(float64(n)/1_000_000) + "M"
	}
}

func trimUnitDecimal(v float64) string {
	return strings.TrimSuffix(strconv.FormatFloat(v, 'f', 1, 64), ".0")
}

func formatDuration(ms int64) string {
	switch {
	case ms <= 0:
		return ""
	case ms < 1000:
		return fmt.Sprintf("%dms", ms)
	default:
		return fmt.Sprintf("%ds", ms/1000)
	}
}

func (m *Messages) renderError(msg client.Message, width int) string {
	bodyW := width - 2
	if bodyW < 20 {
		bodyW = 20
	}
	body := lipgloss.NewStyle().
		Foreground(lipgloss.Color(m.theme.Error)).
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color(m.theme.Error)).
		Padding(0, 1).
		Width(bodyW).
		Render("✗  " + msg.Content)
	return lipgloss.PlaceHorizontal(width, lipgloss.Center, body) + "\n"
}

func (m *Messages) Update(msg tea.Msg) tea.Cmd {
	before := m.vp.YOffset()
	var cmd tea.Cmd
	m.vp, cmd = m.vp.Update(msg)

	if m.vp.YOffset() != before {
		m.detached = !m.vp.AtBottom()
	}
	return cmd
}

func (m *Messages) View() string {
	return m.vp.View()
}

func messagesEqual(a, b []client.Message) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Seq != b[i].Seq || a[i].Content != b[i].Content || a[i].Role != b[i].Role ||
			a[i].Status != b[i].Status || a[i].DurationMs != b[i].DurationMs ||
			a[i].ToolArg != b[i].ToolArg || a[i].ToolOutput != b[i].ToolOutput {
			return false
		}
	}
	return true
}
