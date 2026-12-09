package client

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/gotd/td/tg"
)

var t0 = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

const (
	selfID  = 1
	aliceID = 2
	bobID   = 3
	groupID = 10
	chanID  = 20
)

func newTestState() *State {
	s := NewState()
	s.SetSelf(&tg.User{ID: selfID, FirstName: "Me"})
	s.ApplyEntities(
		[]tg.UserClass{
			&tg.User{ID: aliceID, FirstName: "Alice", Contact: true, AccessHash: 22},
			&tg.User{ID: bobID, FirstName: "Bob", AccessHash: 33},
		},
		[]tg.ChatClass{
			&tg.Chat{ID: groupID, Title: "Group"},
			&tg.Channel{ID: chanID, Title: "News", Broadcast: true, AccessHash: 44},
		},
	)
	return s
}

func msgIn(id int, from int64, date time.Time, text string) *tg.Message {
	return withFlags(&tg.Message{ID: id, PeerID: &tg.PeerUser{UserID: selfID}, FromID: &tg.PeerUser{UserID: from}, Date: int(date.Unix()), Message: text})
}

func withFlags(m *tg.Message) *tg.Message {
	m.SetFlags()
	return m
}

func msgOut(id int, to int64, date time.Time, text string) *tg.Message {
	return withFlags(&tg.Message{ID: id, Out: true, PeerID: &tg.PeerUser{UserID: to}, FromID: &tg.PeerUser{UserID: selfID}, Date: int(date.Unix()), Message: text})
}

func dialog(p tg.PeerClass, top, readIn, unread int) *tg.Dialog {
	return &tg.Dialog{Peer: p, TopMessage: top, ReadInboxMaxID: readIn, UnreadCount: unread}
}

func peerIDs(views []DialogView) []PeerID {
	out := make([]PeerID, 0, len(views))
	for _, v := range views {
		out = append(out, v.Peer.ID)
	}
	return out
}

func TestIncomingPrivateMessageIsKeyedByAuthor(t *testing.T) {
	s := newTestState()
	m, ok := s.convert(msgIn(5, aliceID, t0, "hi"))
	require.True(t, ok)
	require.Equal(t, User(aliceID), m.Peer)
}

func TestNewMessageUnreadAndTop(t *testing.T) {
	s := newTestState()
	s.ApplyDialogs(
		[]tg.DialogClass{dialog(&tg.PeerUser{UserID: aliceID}, 5, 5, 0)},
		[]tg.MessageClass{msgIn(5, aliceID, t0, "hi")},
		nil, nil, true,
	)
	c := s.ApplyUpdates([]tg.UpdateClass{
		&tg.UpdateNewMessage{Message: msgIn(6, aliceID, t0.Add(time.Minute), "there")},
	}, nil, nil, t0)
	require.True(t, c.Dialogs)
	require.Empty(t, c.Refresh)

	d, ok := s.Dialog(User(aliceID))
	require.True(t, ok)
	require.Equal(t, 6, d.TopMessage)
	require.Equal(t, 1, d.UnreadCount)
	require.Equal(t, "there", d.Top.Text)

	// Our own reply reads everything before it.
	s.ApplyUpdates([]tg.UpdateClass{
		&tg.UpdateNewMessage{Message: msgOut(7, aliceID, t0.Add(2*time.Minute), "ok")},
	}, nil, nil, t0)
	d, _ = s.Dialog(User(aliceID))
	require.Equal(t, 0, d.UnreadCount)
	require.Equal(t, 7, d.TopMessage)
}

func TestNewMessageUnknownDialogRefreshes(t *testing.T) {
	s := newTestState()
	c := s.ApplyUpdates([]tg.UpdateClass{
		&tg.UpdateNewMessage{Message: msgIn(9, bobID, t0, "hello")},
	}, nil, nil, t0)
	require.Equal(t, []PeerID{User(bobID)}, c.Refresh)
	d, ok := s.Dialog(User(bobID))
	require.True(t, ok)
	require.Equal(t, 1, d.UnreadCount)
}

func TestHistoryAppendOnlyAtEnd(t *testing.T) {
	s := newTestState()
	alice := User(aliceID)
	s.ApplyDialogs([]tg.DialogClass{dialog(&tg.PeerUser{UserID: aliceID}, 3, 3, 0)}, nil, nil, nil, true)
	s.ApplyHistory(alice, []tg.MessageClass{
		msgIn(3, aliceID, t0, "c"), msgIn(1, aliceID, t0, "a"), msgIn(2, aliceID, t0, "b"),
	}, nil, nil, Around, true, true)

	h := s.History(alice)
	require.Len(t, h.Messages, 3)
	require.Equal(t, 1, h.Messages[0].ID)
	require.Equal(t, 3, h.Messages[2].ID)

	c := s.ApplyUpdates([]tg.UpdateClass{&tg.UpdateNewMessage{Message: msgIn(4, aliceID, t0, "d")}}, nil, nil, t0)
	require.True(t, c.HasHistory(alice))
	require.Len(t, s.History(alice).Messages, 4)

	// Jumped away from the end: new messages don't join the range.
	s.ApplyHistory(alice, []tg.MessageClass{msgIn(1, aliceID, t0, "a")}, nil, nil, Around, true, false)
	c = s.ApplyUpdates([]tg.UpdateClass{&tg.UpdateNewMessage{Message: msgIn(5, aliceID, t0, "e")}}, nil, nil, t0)
	require.False(t, c.HasHistory(alice))
	require.Len(t, s.History(alice).Messages, 1)
}

func TestDeleteByIndex(t *testing.T) {
	s := newTestState()
	alice := User(aliceID)
	s.ApplyDialogs(
		[]tg.DialogClass{dialog(&tg.PeerUser{UserID: aliceID}, 2, 2, 0)},
		[]tg.MessageClass{msgIn(2, aliceID, t0, "b")},
		nil, nil, true,
	)
	s.ApplyHistory(alice, []tg.MessageClass{msgIn(1, aliceID, t0, "a"), msgIn(2, aliceID, t0, "b")}, nil, nil, Around, true, true)

	c := s.ApplyUpdates([]tg.UpdateClass{&tg.UpdateDeleteMessages{Messages: []int{2}}}, nil, nil, t0)
	require.True(t, c.HasHistory(alice))
	require.Empty(t, c.Refresh)
	d, _ := s.Dialog(alice)
	require.Equal(t, 1, d.TopMessage, "the previous message becomes the top")
	require.Len(t, s.History(alice).Messages, 1)

	// Unknown ids are ignored.
	c = s.ApplyUpdates([]tg.UpdateClass{&tg.UpdateDeleteMessages{Messages: []int{100}}}, nil, nil, t0)
	require.True(t, c.Empty())
}

func TestDeleteTopWithoutHistoryRefreshes(t *testing.T) {
	s := newTestState()
	s.ApplyDialogs(
		[]tg.DialogClass{dialog(&tg.PeerChannel{ChannelID: chanID}, 50, 50, 0)},
		nil, nil, nil, true,
	)
	c := s.ApplyUpdates([]tg.UpdateClass{&tg.UpdateDeleteChannelMessages{ChannelID: chanID, Messages: []int{50}}}, nil, nil, t0)
	require.Equal(t, []PeerID{Channel(chanID)}, c.Refresh)
}

func TestReadInboxAndOutbox(t *testing.T) {
	s := newTestState()
	alice := User(aliceID)
	s.ApplyDialogs([]tg.DialogClass{dialog(&tg.PeerUser{UserID: aliceID}, 10, 5, 5)}, nil, nil, nil, true)

	s.ApplyUpdates([]tg.UpdateClass{&tg.UpdateReadHistoryInbox{Peer: &tg.PeerUser{UserID: aliceID}, MaxID: 8, StillUnreadCount: 2}}, nil, nil, t0)
	d, _ := s.Dialog(alice)
	require.Equal(t, 2, d.UnreadCount)
	require.Equal(t, 8, d.ReadInboxMaxID)

	s.ReadInbox(alice, 10)
	d, _ = s.Dialog(alice)
	require.Equal(t, 0, d.UnreadCount)

	s.ApplyUpdates([]tg.UpdateClass{&tg.UpdateReadHistoryOutbox{Peer: &tg.PeerUser{UserID: aliceID}, MaxID: 9}}, nil, nil, t0)
	d, _ = s.Dialog(alice)
	require.Equal(t, 9, d.ReadOutboxMaxID)
}

func TestDialogOrder(t *testing.T) {
	s := newTestState()
	s.ApplyDialogs(
		[]tg.DialogClass{
			&tg.Dialog{Peer: &tg.PeerChat{ChatID: groupID}, TopMessage: 1, Pinned: true},
			dialog(&tg.PeerUser{UserID: aliceID}, 2, 0, 0),
			dialog(&tg.PeerUser{UserID: bobID}, 3, 0, 0),
		},
		[]tg.MessageClass{
			&tg.Message{ID: 1, PeerID: &tg.PeerChat{ChatID: groupID}, Date: int(t0.Unix())},
			msgIn(2, aliceID, t0.Add(time.Hour), "a"),
			msgIn(3, bobID, t0.Add(2*time.Hour), "b"),
		},
		nil, nil, true,
	)
	require.Equal(t, []PeerID{Chat(groupID), User(bobID), User(aliceID)}, peerIDs(s.Dialogs(nil, t0)))

	// A draft newer than the last message moves the dialog up.
	s.ApplyUpdates([]tg.UpdateClass{&tg.UpdateDraftMessage{
		Peer:  &tg.PeerUser{UserID: aliceID},
		Draft: &tg.DraftMessage{Message: "draft", Date: int(t0.Add(3 * time.Hour).Unix())},
	}}, nil, nil, t0)
	require.Equal(t, []PeerID{Chat(groupID), User(aliceID), User(bobID)}, peerIDs(s.Dialogs(nil, t0)))

	// Pinning puts a dialog on top of the pinned ones.
	s.ApplyUpdates([]tg.UpdateClass{&tg.UpdateDialogPinned{Pinned: true, Peer: &tg.DialogPeer{Peer: &tg.PeerUser{UserID: bobID}}}}, nil, nil, t0)
	require.Equal(t, []PeerID{User(bobID), Chat(groupID), User(aliceID)}, peerIDs(s.Dialogs(nil, t0)))

	// Explicit order.
	s.ApplyUpdates([]tg.UpdateClass{func() tg.UpdateClass {
		u := &tg.UpdatePinnedDialogs{}
		u.SetOrder([]tg.DialogPeerClass{&tg.DialogPeer{Peer: &tg.PeerUser{UserID: aliceID}}})
		return u
	}()}, nil, nil, t0)
	require.Equal(t, []PeerID{User(aliceID), User(bobID), Chat(groupID)}, peerIDs(s.Dialogs(nil, t0)))
}

func TestFolders(t *testing.T) {
	s := newTestState()
	s.ApplyDialogs(
		[]tg.DialogClass{
			dialog(&tg.PeerUser{UserID: aliceID}, 1, 1, 0),
			dialog(&tg.PeerUser{UserID: bobID}, 2, 0, 1),
			dialog(&tg.PeerChat{ChatID: groupID}, 3, 0, 4),
			dialog(&tg.PeerChannel{ChannelID: chanID}, 4, 4, 0),
		},
		nil, nil, nil, true,
	)
	s.SetFolders([]tg.DialogFilterClass{
		&tg.DialogFilterDefault{},
		&tg.DialogFilter{ID: 2, Title: tg.TextWithEntities{Text: "Personal"}, Contacts: true, NonContacts: true},
		&tg.DialogFilter{ID: 3, Title: tg.TextWithEntities{Text: "Unread"}, Groups: true, Contacts: true, NonContacts: true, ExcludeRead: true},
		&tg.DialogFilter{ID: 4, Title: tg.TextWithEntities{Text: "Work"},
			IncludePeers: []tg.InputPeerClass{&tg.InputPeerChannel{ChannelID: chanID}},
			ExcludePeers: []tg.InputPeerClass{&tg.InputPeerUser{UserID: aliceID}},
			Contacts:     true,
		},
	})
	f := s.Folders()
	require.Len(t, f, 4)
	require.True(t, f[0].Default)

	require.ElementsMatch(t, []PeerID{User(aliceID), User(bobID)}, peerIDs(s.Dialogs(&f[1], t0)))
	require.ElementsMatch(t, []PeerID{User(bobID), Chat(groupID)}, peerIDs(s.Dialogs(&f[2], t0)))
	require.ElementsMatch(t, []PeerID{Channel(chanID)}, peerIDs(s.Dialogs(&f[3], t0)))
}

func TestTyping(t *testing.T) {
	s := newTestState()
	alice := User(aliceID)
	s.ApplyUpdates([]tg.UpdateClass{&tg.UpdateUserTyping{UserID: aliceID, Action: &tg.SendMessageTypingAction{}}}, nil, nil, t0)
	require.Equal(t, []string{"Alice is typing"}, s.TypingNames(alice, t0.Add(time.Second)))
	require.Empty(t, s.TypingNames(alice, t0.Add(typingTimeout)))

	s.ApplyUpdates([]tg.UpdateClass{&tg.UpdateUserTyping{UserID: aliceID, Action: &tg.SendMessageTypingAction{}}}, nil, nil, t0)
	s.ApplyUpdates([]tg.UpdateClass{&tg.UpdateUserTyping{UserID: aliceID, Action: &tg.SendMessageCancelAction{}}}, nil, nil, t0)
	require.Empty(t, s.TypingNames(alice, t0))

	// A message ends typing.
	s.ApplyUpdates([]tg.UpdateClass{&tg.UpdateUserTyping{UserID: aliceID, Action: &tg.SendMessageRecordAudioAction{}}}, nil, nil, t0)
	require.Equal(t, []string{"Alice is recording a voice message"}, s.TypingNames(alice, t0))
	s.ApplyUpdates([]tg.UpdateClass{&tg.UpdateNewMessage{Message: msgIn(1, aliceID, t0, "x")}}, nil, nil, t0)
	require.Empty(t, s.TypingNames(alice, t0))
}

func TestEditMessage(t *testing.T) {
	s := newTestState()
	alice := User(aliceID)
	s.ApplyDialogs([]tg.DialogClass{dialog(&tg.PeerUser{UserID: aliceID}, 1, 1, 0)}, []tg.MessageClass{msgIn(1, aliceID, t0, "a")}, nil, nil, true)
	s.ApplyHistory(alice, []tg.MessageClass{msgIn(1, aliceID, t0, "a")}, nil, nil, Around, true, true)

	edited := msgIn(1, aliceID, t0, "a2")
	edited.EditDate = int(t0.Add(time.Minute).Unix())
	edited.SetFlags()
	c := s.ApplyUpdates([]tg.UpdateClass{&tg.UpdateEditMessage{Message: edited}}, nil, nil, t0)
	require.True(t, c.HasHistory(alice))
	m, ok := s.Message(alice, 1)
	require.True(t, ok)
	require.Equal(t, "a2", m.Text)
	require.False(t, m.EditDate.IsZero())
	d, _ := s.Dialog(alice)
	require.Equal(t, "a2", d.Top.Text)
}

func TestServiceText(t *testing.T) {
	s := newTestState()
	m, ok := s.convert(&tg.MessageService{
		ID: 1, PeerID: &tg.PeerChat{ChatID: groupID}, FromID: &tg.PeerUser{UserID: aliceID},
		Action: &tg.MessageActionChatAddUser{Users: []int64{bobID}},
	})
	require.True(t, ok)
	require.Equal(t, "Alice added Bob", m.Service)

	m, _ = s.convert(&tg.MessageService{
		ID: 2, PeerID: &tg.PeerChat{ChatID: groupID}, FromID: &tg.PeerUser{UserID: bobID},
		Action: &tg.MessageActionChatDeleteUser{UserID: bobID},
	})
	require.Equal(t, "Bob left the group", m.Service)
}

func TestMediaSummary(t *testing.T) {
	voice := &tg.MessageMediaDocument{Voice: true, Document: &tg.Document{Attributes: []tg.DocumentAttributeClass{
		&tg.DocumentAttributeAudio{Voice: true, Duration: 75},
	}}}
	require.Equal(t, "voice 1:15", mediaSummary(voice))
	file := &tg.MessageMediaDocument{Document: &tg.Document{Size: 1536, Attributes: []tg.DocumentAttributeClass{
		&tg.DocumentAttributeFilename{FileName: "a.pdf"},
	}}}
	require.Equal(t, "a.pdf 1.5 KB", mediaSummary(file))
	require.Equal(t, "photo", mediaSummary(&tg.MessageMediaPhoto{}))
}

func TestUpdateChannelUnknownDialogRefreshes(t *testing.T) {
	s := newTestState()
	c := s.ApplyUpdates([]tg.UpdateClass{&tg.UpdateChannel{ChannelID: chanID}}, nil, nil, t0)
	require.Equal(t, []PeerID{Channel(chanID)}, c.Refresh, "a channel we were added to")

	s.ApplyDialogs([]tg.DialogClass{&tg.Dialog{Peer: &tg.PeerChannel{ChannelID: chanID}}}, nil, nil, nil, false)
	c = s.ApplyUpdates([]tg.UpdateClass{&tg.UpdateChannel{ChannelID: chanID}}, nil, nil, t0)
	require.Empty(t, c.Refresh, "a known channel")
}
