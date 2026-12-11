package tui

import (
	"context"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/gotd/cli/internal/client"
)

// Keys used in several places.
const (
	keyEnter = "enter"
	keyUp    = "up"
	keyDown  = "down"
	keyEsc   = "esc"
	keyCtrlC = "ctrl+c"
	keyCtrlN = "ctrl+n"
	keyCtrlP = "ctrl+p"
	keyPgUp  = "pgup"
	keyTab   = "tab"
	keyCtrlF = "ctrl+f"

	savedMessages = "Saved Messages"
)

// keyHelp is shown by "?".
func keyHelp() [][2]string {
	return [][2]string{
		{"tab / shift+tab", "switch pane"},
		{"j k ↑ ↓", "move"},
		{"pgup pgdn", "page"},
		{"g G", "top / bottom"},
		{keyEnter, "open chat / send"},
		{"alt+enter", "new line"},
		{"i a", "write a message"},
		{"↑ in empty composer", "edit last message"},
		{keyEsc, "back, cancel"},
		{"[ ] 1-9", "folders"},
		{"/", "filter chats, search in chat"},
		{keyCtrlF, "search all chats"},
		{"r", "reply"},
		{"e", "edit"},
		{"d", "delete"},
		{"f", "forward"},
		{"p", "pin / unpin"},
		{"P", "go to pinned message"},
		{"+", "react"},
		{"c", "comments of a post"},
		{"v", "vote in a poll, stop it"},
		{"b", "bot buttons of a message"},
		{"/ in composer", "bot commands (tab completes)"},
		{"ctrl+o", "bot keyboard"},
		{"A", "archive / unarchive chat"},
		{"y", "copy text"},
		{"s", "show spoilers"},
		{"ctrl+k", "commands"},
		{"q, ctrl+c twice", "quit"},
	}
}

func (m *Model) onKey(k tea.KeyPressMsg) tea.Cmd {
	if m.overlay != nil {
		return m.overlay.update(m, k)
	}
	s := k.String()
	switch s {
	case keyCtrlC:
		if !m.quitAt.IsZero() && m.now().Sub(m.quitAt) < quitWindow {
			return m.quit()
		}
		m.quitAt = m.now()
		return nil
	case "ctrl+k":
		m.overlay = newPalette(m)
		return nil
	case keyCtrlF:
		m.overlay = newSearch(m, true)
		return nil
	case keyTab:
		if m.focus == focusComposer {
			if cmd, ok := m.commandsKey(k); ok {
				return cmd
			}
		}
		return m.cycleFocus(1)
	case "shift+tab":
		return m.cycleFocus(-1)
	}
	switch m.focus {
	case focusComposer:
		return m.composerKey(k)
	case focusHistory:
		return m.historyKey(k)
	default:
		return m.dialogsKey(k)
	}
}

func (m *Model) quit() tea.Cmd {
	return tea.Batch(m.saveDraft(), tea.Quit)
}

func (m *Model) setFocus(f focus) tea.Cmd {
	if f != focusDialogs && m.peer.IsZero() {
		f = focusDialogs
	}
	m.focus = f
	if f == focusComposer {
		return m.composer.Focus()
	}
	m.composer.Blur()
	return nil
}

func (m *Model) cycleFocus(delta int) tea.Cmd {
	f := (int(m.focus) + delta + 3) % 3
	return m.setFocus(focus(f))
}

func (m *Model) setFolder(i int) {
	if i < 0 || i >= len(m.folders) || i == m.folder {
		return
	}
	m.folder = i
	m.cursor = 0
	m.listTop = 0
	m.refreshDialogs()
}

func (m *Model) dialogsKey(k tea.KeyPressMsg) tea.Cmd {
	s := k.String()
	if m.filtering {
		switch s {
		case keyEsc:
			m.filtering = false
			m.filter = ""
			m.refreshDialogs()
			return nil
		case "backspace":
			if m.filter != "" {
				_, size := utf8.DecodeLastRuneInString(m.filter)
				m.filter = m.filter[:len(m.filter)-size]
				m.refreshDialogs()
			}
			return nil
		case keyEnter:
			m.filtering = false
			return m.openSelected()
		case keyUp, keyDown, keyCtrlN, keyCtrlP:
		default:
			if k.Text != "" {
				m.filter += k.Text
				m.refreshDialogs()
				return nil
			}
		}
	}
	page := max(m.mainHeight()/2-1, 1)
	switch s {
	case "j", keyDown, keyCtrlN:
		m.cursor = min(m.cursor+1, len(m.dialogs)-1)
	case "k", keyUp, keyCtrlP:
		m.cursor = max(m.cursor-1, 0)
	case "pgdown", "ctrl+d":
		m.cursor = min(m.cursor+page, len(m.dialogs)-1)
	case keyPgUp, "ctrl+u":
		m.cursor = max(m.cursor-page, 0)
	case "g", "home":
		m.cursor = 0
	case "G", "end":
		m.cursor = max(len(m.dialogs)-1, 0)
	case keyEnter, "l", "right":
		return m.openSelected()
	case "[":
		m.setFolder(m.folder - 1)
	case "]":
		m.setFolder(m.folder + 1)
	case "/":
		m.filtering = true
	case keyEsc:
		if m.filter != "" {
			m.filter = ""
			m.refreshDialogs()
		}
	case "i", "a":
		return m.setFocus(focusComposer)
	case "A":
		if m.cursor >= 0 && m.cursor < len(m.dialogs) {
			return m.toggleArchive(m.dialogs[m.cursor].Dialog.Peer)
		}
	case "?":
		m.overlay = &helpOverlay{}
	case "q":
		return m.quit()
	default:
		if len(s) == 1 && s[0] >= '1' && s[0] <= '9' {
			m.setFolder(int(s[0] - '1'))
		}
	}
	m.cursor = max(m.cursor, 0)
	return nil
}

func (m *Model) openSelected() tea.Cmd {
	if m.cursor < 0 || m.cursor >= len(m.dialogs) {
		return nil
	}
	cmd := m.openDialog(m.dialogs[m.cursor].Dialog.Peer, 0)
	return tea.Batch(cmd, m.setFocus(focusComposer))
}

func (m *Model) historyKey(k tea.KeyPressMsg) tea.Cmd {
	page := max(m.historyHeight()/3, 1)
	switch k.String() {
	case "j", keyDown, keyCtrlN:
		return m.moveSelection(1)
	case "k", keyUp, keyCtrlP:
		return m.moveSelection(-1)
	case "pgdown", "ctrl+d":
		return m.moveSelection(page)
	case keyPgUp, "ctrl+u":
		return m.moveSelection(-page)
	case "g", "home":
		return m.moveSelection(-len(m.hist.Messages))
	case "G", "end":
		return m.toBottom()
	case "h", "left", keyEsc:
		return m.setFocus(focusDialogs)
	case keyEnter, "i", "a":
		return m.setFocus(focusComposer)
	case "r":
		if msg, ok := m.selected(); ok && !msg.IsService() {
			m.mode, m.modeMsg = composeReply, msg
			m.layoutComposer()
			return m.setFocus(focusComposer)
		}
	case "e":
		return m.startEdit()
	case "d":
		if msg, ok := m.selected(); ok {
			m.overlay = newDeleteOverlay(m, msg)
		}
	case "f":
		if msg, ok := m.selected(); ok && !msg.IsService() {
			m.overlay = newForwardPicker(m, msg)
		}
	case "p":
		return m.togglePin()
	case "P":
		return m.jumpPinned()
	case "c":
		return m.openComments()
	case "v":
		if msg, ok := m.selected(); ok && msg.Poll != nil {
			m.overlay = newVoteOverlay(m, msg)
		} else {
			m.setStatus("no poll", false)
		}
	case "+":
		if msg, ok := m.selected(); ok && !msg.IsService() {
			m.overlay = newReactionPicker(m, msg)
		}
	case "b":
		if msg, ok := m.selected(); ok && len(msg.Buttons) > 0 {
			m.overlay = newButtonsPicker(msg)
		} else {
			m.setStatus("no buttons", false)
		}
	case "A":
		return m.toggleArchive(m.peer)
	case "y":
		if msg, ok := m.selected(); ok {
			m.setStatus("copied", false)
			return tea.SetClipboard(msg.Text)
		}
	case "s":
		if msg, ok := m.selected(); ok {
			m.revealed[msg.ID] = !m.revealed[msg.ID]
		}
	case "/":
		m.overlay = newSearch(m, false)
	case "?":
		m.overlay = &helpOverlay{}
	case "q":
		return m.quit()
	}
	return nil
}

func (m *Model) startEdit() tea.Cmd {
	msg, ok := m.selected()
	if !ok || !m.canEdit(&msg) {
		m.setStatus("can't edit this message", true)
		return nil
	}
	m.mode, m.modeMsg = composeEdit, msg
	m.composer.SetValue(msg.Text)
	m.layoutComposer()
	return m.setFocus(focusComposer)
}

func (m *Model) canEdit(msg *client.Message) bool {
	if msg.IsService() || msg.Text == "" && msg.Media == "" {
		return false
	}
	return msg.Out || m.peer == m.st.Self()
}

func (m *Model) composerKey(k tea.KeyPressMsg) tea.Cmd {
	if cmd, ok := m.commandsKey(k); ok {
		return cmd
	}
	switch k.String() {
	case "ctrl+o":
		if kb := m.keyboard(); kb != nil {
			m.overlay = newKeyboardPicker(kb)
		} else {
			m.setStatus("no bot keyboard", false)
		}
		return nil
	case keyEsc:
		if m.mode != composeNew {
			if m.mode == composeEdit {
				m.composer.Reset()
			}
			m.mode = composeNew
			m.layoutComposer()
			return nil
		}
		return m.setFocus(focusHistory)
	case keyEnter:
		return m.submit()
	case keyUp:
		if m.composer.Value() == "" && m.mode == composeNew {
			// Edit the last own message, as Telegram Desktop does.
			for i := len(m.hist.Messages) - 1; i >= 0; i-- {
				msg := m.hist.Messages[i]
				if m.canEdit(&msg) {
					m.selID = msg.ID
					return m.startEdit()
				}
			}
			return nil
		}
	case keyPgUp:
		cmd := m.setFocus(focusHistory)
		return tea.Batch(cmd, m.moveSelection(-max(m.historyHeight()/3, 1)))
	}
	before := m.composer.Value()
	var cmd tea.Cmd
	m.composer, cmd = m.composer.Update(k)
	m.layoutComposer()
	if m.composer.Value() != before {
		m.cmdSel = 0
	}
	return tea.Batch(cmd, m.typing(before))
}

// typing tells the chat we are typing, at most every typingEvery.
func (m *Model) typing(before string) tea.Cmd {
	after := m.composer.Value()
	if after == before || after == "" || m.mode == composeEdit || m.peer.IsZero() {
		return nil
	}
	if p, ok := m.st.Peer(m.peer); ok && (p.Self || p.Broadcast) {
		return nil
	}
	now := m.now()
	if now.Sub(m.lastTyping) < typingEvery {
		return nil
	}
	m.lastTyping = now
	peer := m.peer
	return func() tea.Msg {
		_ = m.b.SetTyping(m.ctx, peer)
		return nil
	}
}

func (m *Model) submit() tea.Cmd {
	text := strings.TrimSpace(m.composer.Value())
	if text == "" && m.canStart() {
		text = "/start"
	}
	if text == "" || m.peer.IsZero() {
		return nil
	}
	peer := m.peer
	mode, target := m.mode, m.modeMsg
	m.composer.Reset()
	m.mode = composeNew
	m.lastTyping = m.now().Add(-typingEvery)
	m.layoutComposer()
	if mode == composeEdit {
		if text == target.Text {
			return nil
		}
		return m.run(func(ctx context.Context) error {
			return m.b.Edit(ctx, peer, target.ID, text)
		}, "")
	}
	m.follow = true
	reply := 0
	if mode == composeReply {
		reply = target.ID
	}
	if reply == 0 && m.topic > client.GeneralTopic {
		// A message of a topic replies to the topic's first message.
		reply = m.topic
	}
	return tea.Batch(m.run(func(ctx context.Context) error {
		return m.b.Send(ctx, peer, text, reply)
	}, ""), m.toBottom())
}

func (m *Model) onWheel(w tea.MouseWheelMsg) tea.Cmd {
	if m.overlay != nil {
		return nil
	}
	delta := 0
	switch w.Button {
	case tea.MouseWheelUp:
		delta = -1
	case tea.MouseWheelDown:
		delta = 1
	default:
		return nil
	}
	if w.X < m.listWidth() && m.showList() {
		m.cursor = min(max(m.cursor+delta, 0), max(len(m.dialogs)-1, 0))
		return nil
	}
	if m.peer.IsZero() {
		return nil
	}
	return m.moveSelection(delta)
}
