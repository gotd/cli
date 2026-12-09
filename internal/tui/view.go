package tui

import (
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/gotd/cli/internal/client"
)

const maxComposerLines = 6

func (m *Model) narrow() bool { return m.w < narrowWidth }

// showList reports whether the dialog list is on screen.
func (m *Model) showList() bool {
	return !m.narrow() || m.focus == focusDialogs || m.peer.IsZero()
}

// showHistory reports whether the history pane is on screen.
func (m *Model) showHistory() bool {
	return !m.narrow() || !m.showList()
}

func (m *Model) listWidth() int {
	if m.narrow() {
		return m.w
	}
	return min(max(m.w*3/10, 24), 42)
}

// mainHeight is the height between the tabs and the status bar.
func (m *Model) mainHeight() int {
	return max(m.h-2, 1)
}

func (m *Model) historyWidth() int {
	if m.narrow() {
		return m.w
	}
	return max(m.w-m.listWidth()-1, 10)
}

func (m *Model) composerHeight() int {
	h := 1 + m.composer.Height()
	if m.mode != composeNew {
		h++
	}
	cmds, _ := m.shownCommands()
	h += len(cmds)
	if kb := m.keyboard(); kb != nil {
		h += len(m.keyboardView(kb, m.historyWidth()))
	}
	return h
}

// historyHeight is the height of the message area.
func (m *Model) historyHeight() int {
	h := m.mainHeight() - lipgloss.Height(m.chatHeader(m.historyWidth())) - m.composerHeight()
	if len(m.st.TypingNames(m.peer, m.now())) > 0 && h > 1 {
		h--
	}
	return max(h, 1)
}

// layoutComposer sizes the composer to its text.
func (m *Model) layoutComposer() {
	m.composer.SetWidth(max(m.historyWidth()-2, 10))
	lines := strings.Count(m.composer.Value(), "\n") + 1
	// Wrapped lines count too.
	if w := m.historyWidth() - 2; w > 0 {
		lines = 0
		for _, l := range strings.Split(m.composer.Value(), "\n") {
			lines += max((lipgloss.Width(l)+w-1)/w, 1)
		}
	}
	m.composer.SetHeight(min(max(lines, 1), maxComposerLines))
}

func (m *Model) composerView(width int) string {
	var b strings.Builder
	b.WriteString(m.th.Border.Render(strings.Repeat("─", width)))
	b.WriteByte('\n')
	for _, l := range m.commandsView(width) {
		b.WriteString(l)
		b.WriteByte('\n')
	}
	switch m.mode {
	case composeReply:
		b.WriteString(truncate(m.th.Gutter.Render("↳ Reply to ")+m.replyPreview(m.modeMsg.ID)+m.th.Faint.Render("  esc cancel"), width))
		b.WriteByte('\n')
	case composeEdit:
		b.WriteString(truncate(m.th.Gutter.Render("✎ Editing ")+m.th.Faint.Render(preview(&m.modeMsg)+"  esc cancel"), width))
		b.WriteByte('\n')
	}
	prefix := "  "
	if m.focus == focusComposer {
		prefix = m.th.Gutter.Render("› ")
	}
	view := m.composer.View()
	if m.composer.Value() == "" {
		switch kb := m.keyboard(); {
		case m.canStart():
			view = m.th.Gutter.Render("[ START ]") + m.th.Faint.Render("  enter to start the bot")
		case kb != nil && kb.Placeholder != "":
			view = m.th.Faint.Render(kb.Placeholder)
		}
	}
	lines := strings.Split(view, "\n")
	for i, l := range lines {
		if i > 0 {
			b.WriteByte('\n')
			b.WriteString("  ")
		} else {
			b.WriteString(prefix)
		}
		b.WriteString(l)
	}
	if kb := m.keyboard(); kb != nil {
		for _, l := range m.keyboardView(kb, width) {
			b.WriteByte('\n')
			b.WriteString(l)
		}
	}
	return b.String()
}

func (m *Model) tabsView() string {
	var parts []string
	for i, f := range m.folders {
		title := f.Title
		if f.Default {
			title = "All"
		}
		if i == m.folder {
			parts = append(parts, m.th.TabActive.Render(title))
		} else {
			parts = append(parts, m.th.Tab.Render(title))
		}
	}
	return truncate(strings.Join(parts, m.th.Faint.Render("│")), m.w)
}

func (m *Model) statusView() string {
	left := m.opt.Account
	if m.loading {
		left += " · loading chats…"
	}
	right := "ctrl+k commands · ? keys"
	if m.filtering || m.filter != "" {
		right = "filter: " + m.filter + "▏ esc clear"
	}
	if !m.quitAt.IsZero() && m.now().Sub(m.quitAt) < quitWindow {
		right = "press ctrl+c again to quit"
	}
	if m.status != "" {
		st := m.status
		if m.statusErr {
			st = m.th.Error.Render(st)
		}
		left += " · " + st
	}
	gap := m.w - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		return m.th.Status.Render(truncate(left, m.w))
	}
	return m.th.Status.Render(left + strings.Repeat(" ", gap) + right)
}

// listView renders the dialog list, two lines per dialog.
func (m *Model) listView(width, height int) string {
	rows := max(height/2, 1)
	if m.cursor < m.listTop {
		m.listTop = m.cursor
	}
	if m.cursor >= m.listTop+rows {
		m.listTop = m.cursor - rows + 1
	}
	m.listTop = max(min(m.listTop, len(m.dialogs)-rows), 0)
	var lines []string
	for i := m.listTop; i < len(m.dialogs) && i < m.listTop+rows; i++ {
		a, b := m.dialogRow(&m.dialogs[i], width)
		if i == m.cursor {
			style := m.th.Selected
			if m.focus != focusDialogs {
				style = lipgloss.NewStyle().Bold(true)
			}
			a, b = style.Render(a), style.Render(b)
		} else if m.dialogs[i].Dialog.Peer == m.peer {
			a = m.th.Gutter.Render(a)
		}
		lines = append(lines, a, b)
	}
	if len(lines) == 0 {
		msg := "No chats"
		if m.loading {
			msg = "Loading…"
		}
		lines = append(lines, m.th.Faint.Render(" "+msg))
	}
	return lipgloss.NewStyle().Width(width).Height(height).MaxHeight(height).Render(strings.Join(lines, "\n"))
}

func pad(s string, width int) string {
	if w := lipgloss.Width(s); w < width {
		return s + strings.Repeat(" ", width-w)
	}
	return s
}

// dialogRow renders a dialog as two plain lines (styles are applied by the
// caller for the selection, so only light styling is used here).
func (m *Model) dialogRow(d *client.DialogView, width int) (first, second string) {
	inner := width - 2
	name := "?"
	if d.Peer != nil {
		name = d.Peer.Name
		if d.Peer.Self {
			name = savedMessages
		}
	}
	date := ""
	if d.Top != nil {
		date = shortTime(d.Top.Date, m.now())
	}
	if d.Draft.Text != "" && d.Draft.Date.After(topDate(d)) {
		date = shortTime(d.Draft.Date, m.now())
	}
	flags := ""
	if d.Muted(m.now()) {
		flags += " ·"
	}
	nameW := max(inner-lipgloss.Width(date)-lipgloss.Width(flags)-1, 1)
	first = " " + pad(truncate(name, nameW)+flags, inner-lipgloss.Width(date)) + date + " "

	var badge string
	switch {
	case d.UnreadCount > 0:
		badge = strconv.Itoa(d.UnreadCount)
		if d.UnreadMentions > 0 {
			badge = "@ " + badge
		}
	case d.UnreadMark:
		badge = "●"
	case d.Pinned:
		badge = "◆"
	}
	text := m.dialogPreview(d)
	textW := max(inner-lipgloss.Width(badge)-1, 1)
	second = " " + pad(truncate(text, textW), inner-lipgloss.Width(badge)) + badge + " "
	return first, second
}

func topDate(d *client.DialogView) (t time.Time) {
	if d.Top != nil {
		return d.Top.Date
	}
	return t
}

func (m *Model) dialogPreview(d *client.DialogView) string {
	if typing := m.st.TypingNames(d.Dialog.Peer, m.now()); len(typing) > 0 {
		if d.Dialog.Peer.Kind == client.KindUser {
			return "typing…"
		}
		return strings.Join(typing, ", ") + "…"
	}
	if d.Draft.Text != "" && d.Dialog.Peer != m.peer {
		return "Draft: " + oneLine(d.Draft.Text)
	}
	if d.Top == nil {
		return ""
	}
	text := preview(d.Top)
	switch {
	case d.Top.IsService():
	case d.Top.Out && d.Dialog.Peer != m.st.Self():
		tick := "✓ "
		if d.Top.ID <= d.ReadOutboxMaxID {
			tick = "✓✓ "
		}
		text = tick + text
	case d.Peer != nil && d.Peer.IsGroup() && !d.Top.From.IsZero():
		text = firstName(m.st.Name(d.Top.From)) + ": " + text
	}
	return text
}

func firstName(name string) string {
	if i := strings.IndexByte(name, ' '); i > 0 {
		return name[:i]
	}
	return name
}

// View implements tea.Model.
func (m *Model) View() tea.View {
	if m.w == 0 || m.h == 0 {
		return tea.NewView("")
	}
	mainH := m.mainHeight()
	var main string
	switch {
	case m.showList() && m.showHistory():
		list := m.listView(m.listWidth(), mainH)
		sep := m.th.Border.Render(strings.TrimSuffix(strings.Repeat("│\n", mainH), "\n"))
		hist := m.historyView(m.historyWidth(), mainH)
		main = lipgloss.JoinHorizontal(lipgloss.Top, list, sep, hist)
	case m.showList():
		main = m.listView(m.w, mainH)
	default:
		main = m.historyView(m.w, mainH)
	}
	main = lipgloss.NewStyle().Height(mainH).MaxHeight(mainH).Render(main)
	screen := lipgloss.JoinVertical(lipgloss.Left, m.tabsView(), main, m.statusView())
	if m.overlay != nil {
		screen = placeOverlay(screen, m.overlay.view(m), m.w, m.h)
	}
	v := tea.NewView(screen)
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = "tg"
	if m.peer != (client.PeerID{}) {
		if p, ok := m.st.Peer(m.peer); ok {
			v.WindowTitle = p.Name + " – tg"
		}
	}
	return v
}

// placeOverlay draws a box in the middle of the screen.
func placeOverlay(bg, box string, w, h int) string {
	bgLines := strings.Split(bg, "\n")
	boxLines := strings.Split(box, "\n")
	bw := lipgloss.Width(box)
	top := max((h-len(boxLines))/3, 0)
	left := max((w-bw)/2, 0)
	for i, l := range boxLines {
		y := top + i
		if y >= len(bgLines) {
			break
		}
		bgLine := bgLines[y]
		leftPart := ansi.Truncate(bgLine, left, "")
		leftPart += strings.Repeat(" ", left-ansi.StringWidth(leftPart))
		rightPart := ansi.TruncateLeft(bgLine, left+lipgloss.Width(l), "")
		bgLines[y] = leftPart + l + rightPart
	}
	return strings.Join(bgLines, "\n")
}
