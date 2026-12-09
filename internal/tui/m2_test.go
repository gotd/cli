package tui

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/gotd/td/tg"

	"github.com/gotd/cli/internal/client"
)

func TestPinFlow(t *testing.T) {
	m, b := newTestModel(t)
	// enter opens the chat (and asks for its pins), esc leaves the composer,
	// the newest message is selected.
	press(m, kp("enter"), kp("esc"))
	require.Contains(t, b.calls, "pinned "+client.User(bobaID).String())

	press(m, kp("p"))
	require.Contains(t, screen(m), "Pin message?")
	press(m, kp("m"))
	require.Contains(t, b.calls, "pin one side")

	press(m, kp("p"), kp("y"))
	require.Contains(t, b.calls, "pin")

	// The server pinned it: the bar shows it, p unpins.
	pinned := msg(3, bibaID, bobaID, false, "как дела?")
	pinned.Pinned = true
	boba := client.User(bobaID)
	m.st.SetPinned(boba, []tg.MessageClass{pinned}, nil, nil)
	m.st.ApplyUpdates([]tg.UpdateClass{&tg.UpdatePinnedMessages{Peer: &tg.PeerUser{UserID: bobaID}, Messages: []int{3}, Pinned: true}}, nil, nil, now)
	m.applyChanges(client.Changes{History: []client.PeerID{boba}})
	require.Contains(t, screen(m), "📌 Pinned")

	press(m, kp("k"), kp("P"))
	require.Equal(t, 3, m.selID, "P jumps to the pinned message")
	press(m, kp("p"))
	require.Contains(t, b.calls, "unpin")
}

func TestReactFlow(t *testing.T) {
	m, b := newTestModel(t)
	press(m, kp("enter"), kp("esc"), kp("+"))
	require.Contains(t, screen(m), "React")
	press(m, kp("enter"))
	require.Contains(t, b.calls, "react 👍")

	m.st.ApplyUpdates([]tg.UpdateClass{&tg.UpdateMessageReactions{
		Peer:  &tg.PeerUser{UserID: bobaID},
		MsgID: 3,
		Reactions: tg.MessageReactions{Results: []tg.ReactionCount{
			{Reaction: &tg.ReactionEmoji{Emoticon: "👍"}, Count: 1, ChosenOrder: 1},
		}},
	}}, nil, nil, now)
	m.applyChanges(client.Changes{History: []client.PeerID{client.User(bobaID)}})
	require.Contains(t, screen(m), "👍 1")

	// Our reaction again: taken back.
	press(m, kp("+"), kp("enter"))
	require.Contains(t, b.calls, "react ")
}

func TestArchiveKey(t *testing.T) {
	m, b := newTestModel(t)
	press(m, kp("A"))
	require.Contains(t, b.calls, "archive")
}
