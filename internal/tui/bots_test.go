package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/gotd/td/tg"

	"github.com/gotd/cli/internal/client"
)

const botID = 3

// newBotModel opens the chat with a bot whose history is msgs.
func newBotModel(t *testing.T, msgs ...tg.MessageClass) (*Model, *fakeBackend) {
	t.Helper()
	m, b := newTestModel(t)
	b.botInfo = client.BotInfo{Commands: []client.BotCommand{
		{Command: "start", Description: "Start"},
		{Command: "menu", Description: "Show the menu"},
	}}
	m.st.ApplyEntities([]tg.UserClass{&tg.User{ID: botID, FirstName: "Robot", Username: "robot", Bot: true, AccessHash: 3}}, nil)
	m.st.ApplyHistory(client.User(botID), msgs, nil, nil, client.Around, true, true)
	runCmd(m, m.openDialog(client.User(botID), 0))
	runCmd(m, m.setFocus(focusComposer))
	return m, b
}

func botMsg(id int, text string, markup tg.ReplyMarkupClass) *tg.Message {
	m := msg(id, bibaID, botID, false, text)
	m.SetReplyMarkup(markup)
	return m
}

func ctrl(r rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: r, Mod: tea.ModCtrl} }

func TestBotStart(t *testing.T) {
	m, b := newBotModel(t)
	require.Contains(t, b.calls, "bot info "+client.User(botID).String())
	require.Contains(t, screen(m), "[ START ]")

	press(m, kp("enter"))
	require.Contains(t, b.calls, "send /start")
}

func TestBotCommands(t *testing.T) {
	m, b := newBotModel(t, msg(1, botID, bibaID, true, "/start"))

	press(m, kp("/"))
	s := screen(m)
	require.Contains(t, s, "/start  Start")
	require.Contains(t, s, "/menu  Show the menu")

	// Typing filters, tab completes.
	press(m, kp("m"))
	require.NotContains(t, screen(m), "/start  Start")
	press(m, kp("tab"))
	require.Equal(t, "/menu ", m.composer.Value())

	// Enter sends the highlighted command.
	m.composer.Reset()
	press(m, kp("/"), tea.KeyPressMsg{Code: tea.KeyDown}, kp("enter"))
	require.Contains(t, b.calls, "send /menu")
}

func TestBotInlineButtons(t *testing.T) {
	m, b := newBotModel(t, botMsg(1, "Menu", &tg.ReplyInlineMarkup{Rows: []tg.KeyboardInlineButtonRow{{
		Buttons: []tg.KeyboardInlineButton{
			{Text: "Press", Type: &tg.InlineButtonTypeCallback{Data: []byte("ok")}},
			{Text: "Site", Type: &tg.InlineButtonTypeURL{URL: "https://example.com"}},
		},
	}}}))
	require.Contains(t, screen(m), "[Press] [Site ↗]")

	b.answer = client.CallbackAnswer{Message: "Done!", Alert: true}
	press(m, kp("esc"), kp("b"))
	require.Contains(t, screen(m), "Buttons")
	press(m, kp("enter"))
	require.Contains(t, b.calls, "press 1 ok")
	require.Contains(t, screen(m), "Done!")
	press(m, kp("x"))
	require.Nil(t, m.overlay)

	// A toast goes to the status bar.
	b.answer = client.CallbackAnswer{Message: "Saved"}
	press(m, kp("b"), kp("enter"))
	require.Equal(t, "Saved", m.status)

	// URL buttons are copied without OpenURL.
	press(m, kp("b"), tea.KeyPressMsg{Code: tea.KeyDown}, kp("enter"))
	require.Equal(t, "link copied: https://example.com", m.status)
}

func TestBotKeyboard(t *testing.T) {
	kb := &tg.ReplyKeyboardMarkup{SingleUse: true, Placeholder: "Pick one", Rows: []tg.KeyboardButtonRow{{
		Buttons: []tg.KeyboardButton{{Text: "Yes"}, {Text: "No"}},
	}}}
	m, b := newBotModel(t, msg(1, botID, bibaID, true, "/start"), botMsg(2, "Sure?", kb))
	s := screen(m)
	require.Contains(t, s, "[Yes] [No]")
	require.Contains(t, s, "Pick one")

	press(m, ctrl('o'))
	require.Contains(t, screen(m), "Keyboard")
	press(m, tea.KeyPressMsg{Code: tea.KeyDown}, kp("enter"))
	require.Contains(t, b.calls, "send No")
	require.NotContains(t, screen(m), "[Yes] [No]", "single use")

	// The bot hides its keyboard.
	m.st.ApplyHistory(client.User(botID), []tg.MessageClass{
		botMsg(3, "Again", &tg.ReplyKeyboardMarkup{Rows: kb.Rows}),
		botMsg(4, "Bye", &tg.ReplyKeyboardHide{}),
	}, nil, nil, client.Newer, false, true)
	m.refreshHistory()
	require.NotContains(t, screen(m), "[Yes] [No]")
}
