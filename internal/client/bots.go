package client

import (
	"context"

	"github.com/go-faster/errors"

	"github.com/gotd/td/tg"
)

// ButtonKind is what pressing a button does.
type ButtonKind uint8

// Button kinds.
const (
	// ButtonText sends the button's text (reply keyboards).
	ButtonText ButtonKind = iota + 1
	// ButtonCallback asks the bot with the button's data.
	ButtonCallback
	// ButtonURL opens URL.
	ButtonURL
	// ButtonSwitchInline starts an inline query "@bot Query".
	ButtonSwitchInline
	// ButtonOther is a kind the client does not support.
	ButtonOther
)

// Button is a button of a bot keyboard.
type Button struct {
	Text string
	Kind ButtonKind
	// Data is the callback data of ButtonCallback.
	Data []byte
	// URL of ButtonURL.
	URL string
	// Query of ButtonSwitchInline; SamePeer: in the same chat.
	Query    string
	SamePeer bool
}

// Keyboard is the reply keyboard a bot shows in place of the system one.
type Keyboard struct {
	Rows [][]Button
	// Hide: the bot removed its keyboard.
	Hide bool
	// SingleUse: hide after a button is pressed.
	SingleUse   bool
	Placeholder string
	// MsgID is the message that shows the keyboard.
	MsgID int
}

// BotCommand is a command of a bot's menu.
type BotCommand struct {
	Command     string
	Description string
}

// BotInfo is what the chat with a bot shows: its commands and description.
type BotInfo struct {
	Description string
	Commands    []BotCommand
}

// CallbackAnswer is a bot's answer to a pressed callback button.
type CallbackAnswer struct {
	Message string
	// Alert: show Message in a dialog rather than a toast.
	Alert bool
	URL   string
}

// markupOf converts the reply markup of a message: inline buttons go
// under the message, a reply keyboard replaces the system one.
func markupOf(r tg.ReplyMarkupClass) (inline [][]Button, kb *Keyboard) {
	switch r := r.(type) {
	case *tg.ReplyInlineMarkup:
		for _, row := range r.Rows {
			var out []Button
			for _, b := range row.Buttons {
				out = append(out, inlineButton(b))
			}
			if len(out) > 0 {
				inline = append(inline, out)
			}
		}
		return inline, nil
	case *tg.ReplyKeyboardMarkup:
		kb = &Keyboard{SingleUse: r.SingleUse, Placeholder: r.Placeholder}
		for _, row := range r.Rows {
			var out []Button
			for _, b := range row.Buttons {
				kind := ButtonText
				if _, ok := b.Type.(*tg.ButtonTypeDefault); !ok && b.Type != nil {
					kind = ButtonOther
				}
				out = append(out, Button{Text: b.Text, Kind: kind})
			}
			if len(out) > 0 {
				kb.Rows = append(kb.Rows, out)
			}
		}
		return nil, kb
	case *tg.ReplyKeyboardHide:
		return nil, &Keyboard{Hide: true}
	default:
		return nil, nil
	}
}

func inlineButton(b tg.KeyboardInlineButton) Button {
	out := Button{Text: b.Text, Kind: ButtonOther}
	switch t := b.Type.(type) {
	case *tg.InlineButtonTypeCallback:
		out.Kind, out.Data = ButtonCallback, t.Data
	case *tg.InlineButtonTypeURL:
		out.Kind, out.URL = ButtonURL, t.URL
	case *tg.InlineButtonTypeSwitchInline:
		out.Kind, out.Query, out.SamePeer = ButtonSwitchInline, t.Query, t.SamePeer
	}
	return out
}

// botInfoOf converts the bot_info of users.getFullUser.
func botInfoOf(b tg.BotInfo) BotInfo {
	info := BotInfo{Description: b.Description}
	for _, c := range b.Commands {
		info.Commands = append(info.Commands, BotCommand{Command: c.Command, Description: c.Description})
	}
	return info
}

// SetBotInfo stores what users.getFullUser told about a bot.
func (s *State) SetBotInfo(peer PeerID, info BotInfo, users []tg.UserClass) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.applyEntities(users, nil)
	s.bots[peer] = info
}

// BotInfo returns the commands of a bot; ok is false when not fetched.
func (s *State) BotInfo(peer PeerID) (BotInfo, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	info, ok := s.bots[peer]
	return info, ok
}

// Keyboard returns the reply keyboard of a dialog: the one of the newest
// loaded incoming message with one, as tdesktop's lastKeyboardId. nil when
// there is none or the bot hid it.
func (s *State) Keyboard(peer PeerID) *Keyboard {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, ok := s.histories[peer]
	if !ok {
		return nil
	}
	for i := len(h.Messages) - 1; i >= 0; i-- {
		m := &h.Messages[i]
		if m.Out || m.Keyboard == nil {
			continue
		}
		if m.Keyboard.Hide || m.ID <= s.usedKeyboard[peer] {
			return nil
		}
		kb := *m.Keyboard
		kb.MsgID = m.ID
		return &kb
	}
	return nil
}

// UseKeyboard notes that a button of the reply keyboard of message id was
// pressed: a single-use keyboard hides.
func (s *State) UseKeyboard(peer PeerID, id int) Changes {
	s.mu.Lock()
	defer s.mu.Unlock()
	var c Changes
	if m, ok := s.message(peer, id); !ok || m.Keyboard == nil || !m.Keyboard.SingleUse {
		return c
	}
	s.usedKeyboard[peer] = max(s.usedKeyboard[peer], id)
	c.history(peer)
	return c
}

// LoadBotInfo fetches the commands of a bot.
func (c *Client) LoadBotInfo(ctx context.Context, peer PeerID) error {
	p, ok := c.state.Peer(peer)
	if !ok || peer.Kind != KindUser {
		return errors.Errorf("unknown user %s", peer)
	}
	full, err := c.api.UsersGetFullUser(ctx, &tg.InputUser{UserID: p.ID.ID, AccessHash: p.AccessHash})
	if err != nil {
		return errors.Wrap(err, "users.getFullUser")
	}
	var info BotInfo
	if b, ok := full.FullUser.GetBotInfo(); ok {
		info = botInfoOf(b)
	}
	c.state.SetBotInfo(peer, info, full.Users)
	return nil
}

// PressButton presses a callback button of message id and returns the
// bot's answer.
func (c *Client) PressButton(ctx context.Context, peer PeerID, id int, data []byte) (CallbackAnswer, error) {
	ip, err := c.input(peer)
	if err != nil {
		return CallbackAnswer{}, err
	}
	r, err := c.api.MessagesGetBotCallbackAnswer(ctx, &tg.MessagesGetBotCallbackAnswerRequest{
		Peer: ip, MsgID: id, Data: data,
	})
	if err != nil {
		return CallbackAnswer{}, errors.Wrap(err, "messages.getBotCallbackAnswer")
	}
	return CallbackAnswer{Message: r.Message, Alert: r.Alert, URL: r.URL}, nil
}
