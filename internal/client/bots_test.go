package client

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/gotd/td/tg"
)

func withMarkup(m *tg.Message, r tg.ReplyMarkupClass) *tg.Message {
	m.SetReplyMarkup(r)
	return m
}

func TestMarkupOf(t *testing.T) {
	inline, kb := markupOf(&tg.ReplyInlineMarkup{Rows: []tg.KeyboardInlineButtonRow{
		{Buttons: []tg.KeyboardInlineButton{
			{Text: "A", Type: &tg.InlineButtonTypeCallback{Data: []byte("a")}},
			{Text: "B", Type: &tg.InlineButtonTypeURL{URL: "https://b"}},
		}},
		{Buttons: []tg.KeyboardInlineButton{
			{Text: "C", Type: &tg.InlineButtonTypeSwitchInline{Query: "q", SamePeer: true}},
			{Text: "D", Type: &tg.InlineButtonTypeGame{}},
		}},
	}})
	require.Nil(t, kb)
	require.Equal(t, [][]Button{
		{{Text: "A", Kind: ButtonCallback, Data: []byte("a")}, {Text: "B", Kind: ButtonURL, URL: "https://b"}},
		{{Text: "C", Kind: ButtonSwitchInline, Query: "q", SamePeer: true}, {Text: "D", Kind: ButtonOther}},
	}, inline)

	inline, kb = markupOf(&tg.ReplyKeyboardMarkup{SingleUse: true, Placeholder: "p", Rows: []tg.KeyboardButtonRow{
		{Buttons: []tg.KeyboardButton{{Text: "Yes"}, {Text: "Phone", Type: &tg.ButtonTypeRequestPhone{}}}},
	}})
	require.Nil(t, inline)
	require.Equal(t, &Keyboard{SingleUse: true, Placeholder: "p", Rows: [][]Button{
		{{Text: "Yes", Kind: ButtonText}, {Text: "Phone", Kind: ButtonOther}},
	}}, kb)

	_, kb = markupOf(&tg.ReplyKeyboardHide{})
	require.Equal(t, &Keyboard{Hide: true}, kb)
}

func TestKeyboardState(t *testing.T) {
	s := newTestState()
	bob := User(bobID)
	yes := &tg.ReplyKeyboardMarkup{SingleUse: true, Rows: []tg.KeyboardButtonRow{{Buttons: []tg.KeyboardButton{{Text: "Yes"}}}}}

	s.ApplyHistory(bob, []tg.MessageClass{
		withMarkup(msgIn(1, bobID, t0, "pick"), yes),
		msgIn(2, bobID, t0, "and"),
	}, nil, nil, Around, true, true)
	kb := s.Keyboard(bob)
	require.NotNil(t, kb)
	require.Equal(t, 1, kb.MsgID)
	require.Equal(t, "Yes", kb.Rows[0][0].Text)

	// Single use: gone once pressed.
	s.UseKeyboard(bob, 1)
	require.Nil(t, s.Keyboard(bob))

	// A newer keyboard shows again; a hide removes it.
	s.ApplyHistory(bob, []tg.MessageClass{withMarkup(msgIn(3, bobID, t0, "again"), yes)}, nil, nil, Newer, false, true)
	require.Equal(t, 3, s.Keyboard(bob).MsgID)
	s.ApplyHistory(bob, []tg.MessageClass{withMarkup(msgIn(4, bobID, t0, "bye"), &tg.ReplyKeyboardHide{})}, nil, nil, Newer, false, true)
	require.Nil(t, s.Keyboard(bob))
}
