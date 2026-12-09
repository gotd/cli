package tui

import (
	"context"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/gotd/cli/internal/client"
)

// maxCommands is how many command suggestions are shown above the composer.
const maxCommands = 5

// maxKeyboardRows is how many rows of a reply keyboard are shown.
const maxKeyboardRows = 4

// callbackMsg is the answer of a bot to a pressed callback button.
type callbackMsg struct {
	answer client.CallbackAnswer
	err    error
}

// isBot reports whether the open dialog is a chat with a bot.
func (m *Model) isBot() bool {
	p, ok := m.st.Peer(m.peer)
	return ok && p.ID.Kind == client.KindUser && p.Bot
}

// loadBotInfo fetches the commands of a bot unless known.
func (m *Model) loadBotInfo(peer client.PeerID) tea.Cmd {
	p, ok := m.st.Peer(peer)
	if !ok || !p.Bot || peer.Kind != client.KindUser {
		return nil
	}
	if _, ok := m.st.BotInfo(peer); ok {
		return nil
	}
	return m.run(func(ctx context.Context) error { return m.b.LoadBotInfo(ctx, peer) }, "")
}

// canStart reports whether the chat is with a bot and has no messages:
// Telegram Desktop shows START in place of the composer.
func (m *Model) canStart() bool {
	return m.isBot() && m.hist.AtStart && m.hist.AtEnd && len(m.hist.Messages) == 0
}

// commandSuggestions returns the commands of the bot matching the composer
// text, which is "/" and a prefix of a command.
func (m *Model) commandSuggestions() []client.BotCommand {
	if m.mode == composeEdit {
		return nil
	}
	text := m.composer.Value()
	if !strings.HasPrefix(text, "/") || strings.ContainsAny(text, " \n") {
		return nil
	}
	info, ok := m.st.BotInfo(m.peer)
	if !ok {
		return nil
	}
	prefix := strings.ToLower(text[1:])
	var out []client.BotCommand
	for _, c := range info.Commands {
		if strings.HasPrefix(strings.ToLower(c.Command), prefix) {
			out = append(out, c)
		}
	}
	return out
}

// shownCommands returns the suggestions on screen and the selected one.
func (m *Model) shownCommands() (cmds []client.BotCommand, sel int) {
	cmds = m.commandSuggestions()
	if len(cmds) == 0 {
		return nil, 0
	}
	sel = min(max(m.cmdSel, 0), len(cmds)-1)
	start := max(sel-maxCommands+1, 0)
	end := min(start+maxCommands, len(cmds))
	return cmds[start:end], sel - start
}

// commandsKey handles keys while command suggestions are shown; handled is
// false for keys that go to the composer.
func (m *Model) commandsKey(k tea.KeyPressMsg) (tea.Cmd, bool) {
	cmds := m.commandSuggestions()
	if len(cmds) == 0 {
		return nil, false
	}
	sel := min(max(m.cmdSel, 0), len(cmds)-1)
	switch k.String() {
	case keyUp, keyCtrlP:
		m.cmdSel = max(sel-1, 0)
		return nil, true
	case keyDown, keyCtrlN:
		m.cmdSel = min(sel+1, len(cmds)-1)
		return nil, true
	case keyTab:
		m.composer.SetValue("/" + cmds[sel].Command + " ")
		m.layoutComposer()
		return nil, true
	case keyEnter:
		// Sends the highlighted command, as Telegram Desktop does.
		m.composer.SetValue("/" + cmds[sel].Command)
		return m.submit(), true
	}
	return nil, false
}

// commandsView renders the suggestions above the composer.
func (m *Model) commandsView(width int) []string {
	cmds, sel := m.shownCommands()
	lines := make([]string, 0, len(cmds))
	for i, c := range cmds {
		line := "/" + c.Command
		if c.Description != "" {
			line += "  " + m.th.Faint.Render(c.Description)
		}
		if i == sel {
			line = m.th.Gutter.Render("› ") + line
		} else {
			line = "  " + line
		}
		lines = append(lines, truncate(line, width))
	}
	return lines
}

// keyboard returns the reply keyboard of the open chat, nil if none.
func (m *Model) keyboard() *client.Keyboard {
	if m.peer.IsZero() || m.mode == composeEdit {
		return nil
	}
	return m.st.Keyboard(m.peer)
}

// keyboardView renders the reply keyboard under the composer.
func (m *Model) keyboardView(kb *client.Keyboard, width int) []string {
	var lines []string
	for i, row := range kb.Rows {
		if i == maxKeyboardRows {
			lines = append(lines, m.th.Faint.Render("  … ctrl+o for all buttons"))
			break
		}
		line := "  " + m.buttonsRow(row)
		if i == 0 {
			line += m.th.Faint.Render("  ctrl+o")
		}
		lines = append(lines, truncate(line, width))
	}
	return lines
}

// buttonsRow renders a row of buttons.
func (m *Model) buttonsRow(row []client.Button) string {
	parts := make([]string, 0, len(row))
	for _, b := range row {
		text := b.Text
		switch b.Kind {
		case client.ButtonURL:
			text += " ↗"
		case client.ButtonSwitchInline:
			text += " ↻"
		}
		parts = append(parts, m.th.Gutter.Render("[")+text+m.th.Gutter.Render("]"))
	}
	return strings.Join(parts, " ")
}

// buttonsLines renders the inline keyboard of a message.
func (m *Model) buttonsLines(msg *client.Message, width int) []string {
	lines := make([]string, 0, len(msg.Buttons))
	for _, row := range msg.Buttons {
		lines = append(lines, truncate(m.buttonsRow(row), width))
	}
	return lines
}

// buttonHint describes what pressing a button does.
func buttonHint(b client.Button) string {
	switch b.Kind {
	case client.ButtonCallback:
		return "ask the bot"
	case client.ButtonURL:
		return b.URL
	case client.ButtonSwitchInline:
		return "inline query"
	case client.ButtonText:
		return "send"
	default:
		return "not supported"
	}
}

// newButtonsPicker picks a button of the inline keyboard of msg.
func newButtonsPicker(msg client.Message) *listOverlay {
	var items []listItem
	for _, row := range msg.Buttons {
		for _, b := range row {
			items = append(items, listItem{title: b.Text, hint: buttonHint(b), action: func(m *Model) tea.Cmd {
				return m.pressButton(msg, b)
			}})
		}
	}
	return newListOverlay("Buttons", items)
}

// newKeyboardPicker picks a button of the reply keyboard.
func newKeyboardPicker(kb *client.Keyboard) *listOverlay {
	var items []listItem
	for _, row := range kb.Rows {
		for _, b := range row {
			items = append(items, listItem{title: b.Text, hint: buttonHint(b), action: func(m *Model) tea.Cmd {
				return m.pressKey(kb, b)
			}})
		}
	}
	return newListOverlay("Keyboard", items)
}

// pressButton presses a button of the inline keyboard of msg.
func (m *Model) pressButton(msg client.Message, b client.Button) tea.Cmd {
	peer := m.peer
	switch b.Kind {
	case client.ButtonCallback:
		m.setStatus("waiting for the bot…", false)
		ctx := m.ctx
		return func() tea.Msg {
			a, err := m.b.PressButton(ctx, peer, msg.ID, b.Data)
			return callbackMsg{answer: a, err: err}
		}
	case client.ButtonURL:
		return m.openURL(b.URL)
	case client.ButtonSwitchInline:
		// Without a chat picker the query goes to this chat.
		p, _ := m.st.Peer(peer)
		m.composer.SetValue("@" + p.Username + " " + b.Query)
		m.mode = composeNew
		m.layoutComposer()
		return m.setFocus(focusComposer)
	default:
		m.setStatus("this button is not supported", true)
		return nil
	}
}

// pressKey presses a button of the reply keyboard: sends its text.
func (m *Model) pressKey(kb *client.Keyboard, b client.Button) tea.Cmd {
	if b.Kind != client.ButtonText {
		m.setStatus("this button is not supported", true)
		return nil
	}
	peer := m.peer
	m.follow = true
	return tea.Batch(m.run(func(ctx context.Context) error {
		if err := m.b.Send(ctx, peer, b.Text, 0); err != nil {
			return err
		}
		m.st.UseKeyboard(peer, kb.MsgID)
		return nil
	}, ""), m.toBottom())
}

// onCallback shows the answer of a bot: an alert in a box, a notification
// in the status bar, a URL opened.
func (m *Model) onCallback(msg callbackMsg) tea.Cmd {
	if msg.err != nil {
		m.setStatus(msg.err.Error(), true)
		return nil
	}
	a := msg.answer
	switch {
	case a.Alert && a.Message != "":
		m.status = ""
		m.overlay = &alertOverlay{text: a.Message}
	case a.Message != "":
		m.setStatus(a.Message, false)
	default:
		m.status = ""
	}
	if a.URL != "" {
		return m.openURL(a.URL)
	}
	return nil
}

// openURL opens a link with Options.OpenURL, or copies it.
func (m *Model) openURL(url string) tea.Cmd {
	if m.opt.OpenURL == nil {
		m.setStatus("link copied: "+url, false)
		return tea.SetClipboard(url)
	}
	open := m.opt.OpenURL
	return m.run(func(context.Context) error { return open(url) }, "opened "+url)
}

// alertOverlay shows a bot's alert until a key is pressed.
type alertOverlay struct {
	text string
}

func (a *alertOverlay) update(m *Model, msg tea.Msg) tea.Cmd {
	if _, ok := msg.(tea.KeyPressMsg); ok {
		m.overlay = nil
	}
	return nil
}

func (a *alertOverlay) view(m *Model) string {
	w := overlayWidth(m) - 4
	return m.th.Overlay.Render(strings.Join(wrap(a.text, w), "\n") + "\n\n" + m.th.Faint.Render("any key to close"))
}
