package client

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/gotd/td/tg"
)

func aliceHistory(t *testing.T, ids ...int) *State {
	t.Helper()
	s := newTestState()
	s.ApplyDialogs([]tg.DialogClass{dialog(&tg.PeerUser{UserID: aliceID}, ids[len(ids)-1], 0, 0)}, nil, nil, nil, true)
	var msgs []tg.MessageClass
	for _, id := range ids {
		msgs = append(msgs, msgIn(id, aliceID, t0, "m"))
	}
	s.ApplyHistory(User(aliceID), msgs, nil, nil, Around, true, true)
	return s
}

func TestPins(t *testing.T) {
	s := aliceHistory(t, 1, 2, 3)
	alice := User(aliceID)
	pinned := withFlags(msgIn(1, aliceID, t0, "m"))
	pinned.Pinned = true
	s.SetPinned(alice, []tg.MessageClass{pinned}, nil, nil)

	pins, ok := s.Pinned(alice)
	require.True(t, ok)
	require.Len(t, pins, 1)

	// A loaded message is pinned: added at once, flag set in history.
	c := s.ApplyUpdates([]tg.UpdateClass{&tg.UpdatePinnedMessages{Peer: &tg.PeerUser{UserID: aliceID}, Messages: []int{3}, Pinned: true}}, nil, nil, t0)
	require.True(t, c.HasPins(alice))
	require.Empty(t, c.RefetchPins)
	pins, _ = s.Pinned(alice)
	require.Equal(t, []int{1, 3}, ids(pins))
	m, _ := s.Message(alice, 3)
	require.True(t, m.Pinned)

	// One we don't have: fetch the list again.
	c = s.ApplyUpdates([]tg.UpdateClass{&tg.UpdatePinnedMessages{Peer: &tg.PeerUser{UserID: aliceID}, Messages: []int{100}, Pinned: true}}, nil, nil, t0)
	require.Equal(t, []PeerID{alice}, c.RefetchPins)

	// Unpin, and a deleted pinned message goes too.
	s.ApplyUpdates([]tg.UpdateClass{&tg.UpdatePinnedMessages{Peer: &tg.PeerUser{UserID: aliceID}, Messages: []int{1}}}, nil, nil, t0)
	s.ApplyUpdates([]tg.UpdateClass{&tg.UpdateDeleteMessages{Messages: []int{3}}}, nil, nil, t0)
	pins, _ = s.Pinned(alice)
	require.Empty(t, pins)

	// Not fetched: updates only touch the history.
	_, ok = s.Pinned(User(bobID))
	require.False(t, ok)
}

func ids(msgs []Message) []int {
	out := make([]int, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, m.ID)
	}
	return out
}

func TestReactions(t *testing.T) {
	s := aliceHistory(t, 1, 2)
	alice := User(aliceID)
	c := s.ApplyUpdates([]tg.UpdateClass{&tg.UpdateMessageReactions{
		Peer:  &tg.PeerUser{UserID: aliceID},
		MsgID: 2,
		Reactions: tg.MessageReactions{Results: []tg.ReactionCount{
			{Reaction: &tg.ReactionEmoji{Emoticon: "👍"}, Count: 2, ChosenOrder: 1},
			{Reaction: &tg.ReactionCustomEmoji{DocumentID: 5}, Count: 1},
		}},
	}}, nil, nil, t0)
	require.True(t, c.HasHistory(alice))
	require.True(t, c.Dialogs, "the top message changed")
	m, _ := s.Message(alice, 2)
	require.Equal(t, []Reaction{{Emoji: "👍", Count: 2, Chosen: true}, {Emoji: customReaction, Count: 1}}, m.Reactions)
	require.Equal(t, "👍", m.Chosen())

	d, _ := s.Dialog(alice)
	require.Equal(t, m.Reactions, d.Top.Reactions)

	// Cleared.
	s.ApplyUpdates([]tg.UpdateClass{&tg.UpdateMessageReactions{Peer: &tg.PeerUser{UserID: aliceID}, MsgID: 2}}, nil, nil, t0)
	m, _ = s.Message(alice, 2)
	require.Empty(t, m.Reactions)
}

func TestArchive(t *testing.T) {
	s := newTestState()
	s.ApplyDialogs([]tg.DialogClass{
		dialog(&tg.PeerUser{UserID: aliceID}, 1, 1, 0),
		dialog(&tg.PeerUser{UserID: bobID}, 2, 2, 0),
	}, []tg.MessageClass{msgIn(1, aliceID, t0, "a"), msgIn(2, bobID, t0, "b")}, nil, nil, true)
	require.Len(t, s.Folders(), 1, "no archive tab while it is empty")

	c := s.ApplyUpdates([]tg.UpdateClass{&tg.UpdateFolderPeers{FolderPeers: []tg.FolderPeer{
		{Peer: &tg.PeerUser{UserID: bobID}, FolderID: ArchiveFolderID},
	}}}, nil, nil, t0)
	require.True(t, c.Folders)
	require.Equal(t, []PeerID{User(aliceID)}, peerIDs(s.Dialogs(nil, t0)))

	folders := s.Folders()
	require.Len(t, folders, 2)
	archive := folders[1]
	require.True(t, archive.Archive)
	require.Equal(t, []PeerID{User(bobID)}, peerIDs(s.Dialogs(&archive, t0)))

	// An unknown dialog moved: fetch it.
	c = s.ApplyUpdates([]tg.UpdateClass{&tg.UpdateFolderPeers{FolderPeers: []tg.FolderPeer{
		{Peer: &tg.PeerUser{UserID: 99}, FolderID: ArchiveFolderID},
	}}}, nil, nil, t0)
	require.Equal(t, []PeerID{User(99)}, c.Refresh)
}
