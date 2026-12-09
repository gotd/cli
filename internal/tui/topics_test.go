package tui

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/gotd/td/tg"

	"github.com/gotd/cli/internal/client"
)

const forumID = 10

// topicMsg is a message from Boba in a topic of the forum (0: General).
func topicMsg(id, topic int, text string) *tg.Message {
	m := &tg.Message{
		ID: id, PeerID: &tg.PeerChannel{ChannelID: forumID}, FromID: &tg.PeerUser{UserID: bobaID},
		Date: int(now.Add(time.Duration(10+id) * time.Minute).Unix()), Message: text,
	}
	if topic != 0 {
		r := &tg.MessageReplyHeader{ReplyToMsgID: topic, ForumTopic: true}
		r.SetFlags()
		m.ReplyTo = r
	}
	m.SetFlags()
	return m
}

// newForumModel is the test model with a forum on top of the list.
func newForumModel(t *testing.T) (*Model, *fakeBackend) {
	t.Helper()
	m, b := newTestModel(t)
	forum := &tg.Channel{ID: forumID, AccessHash: 7, Title: "Форум", Megagroup: true, Forum: true}
	forum.SetFlags()
	b.st.ApplyDialogs(
		[]tg.DialogClass{&tg.Dialog{Peer: &tg.PeerChannel{ChannelID: forumID}, TopMessage: 5, UnreadCount: 1}},
		[]tg.MessageClass{topicMsg(5, 3, "новая песня")},
		nil, []tg.ChatClass{forum}, true,
	)
	create := &tg.MessageService{
		ID: 3, PeerID: &tg.PeerChannel{ChannelID: forumID}, FromID: &tg.PeerUser{UserID: bobaID},
		Date: int(now.Unix()), Action: &tg.MessageActionTopicCreate{Title: "Музыка"},
	}
	create.SetFlags()
	music := &tg.ForumTopic{ID: 3, Title: "Музыка", TopMessage: 5, UnreadCount: 1, Peer: &tg.PeerChannel{ChannelID: forumID}}
	music.SetFlags()
	general := &tg.ForumTopic{ID: 1, Title: "General", TopMessage: 4, Peer: &tg.PeerChannel{ChannelID: forumID}}
	general.SetFlags()
	b.topics = &tg.MessagesForumTopics{
		Topics:   []tg.ForumTopicClass{music, general},
		Messages: []tg.MessageClass{topicMsg(5, 3, "новая песня"), topicMsg(4, 0, "всем привет")},
	}
	b.thread = []tg.MessageClass{create, topicMsg(5, 3, "новая песня")}
	m.applyChanges(client.Changes{Dialogs: true})
	m.cursor = 0
	return m, b
}

func TestForumTopicPicker(t *testing.T) {
	m, b := newForumModel(t)
	require.Equal(t, client.Channel(forumID), m.dialogs[0].Dialog.Peer)

	// Opening a forum offers its topics.
	press(m, kp("enter"))
	require.Contains(t, b.calls, "topics channel:10")
	s := screen(m)
	require.Contains(t, s, "Topics")
	require.Contains(t, s, "Музыка")
	require.Contains(t, s, "1 unread")
	require.Contains(t, s, "All messages")

	press(m, kp("enter"))
	require.Nil(t, m.overlay)
	require.Equal(t, 3, m.topic)
	require.Contains(t, b.calls, "thread channel:10 3")
	s = screen(m)
	require.Contains(t, s, "Форум › Музыка")
	require.Contains(t, s, "новая песня")
	require.NotContains(t, s, "reply to", "a topic message is not a reply")
	require.Contains(t, b.calls, "read topic 3 5")

	// A message goes to the topic.
	typeText(m, "класс")
	press(m, kp("enter"))
	require.Contains(t, b.calls, "send класс")
	require.Contains(t, b.calls, "reply 3")
}

func TestForumAllMessages(t *testing.T) {
	m, b := newForumModel(t)
	press(m, kp("enter"), kp("up"))
	for range 3 {
		press(m, kp("tab"))
	}
	press(m, kp("enter"))
	require.Zero(t, m.topic)
	require.Contains(t, screen(m), "Форум")
	require.NotContains(t, screen(m), "Форум ›")

	// General takes no reply.
	typeText(m, "всем")
	press(m, kp("enter"))
	require.Contains(t, b.calls, "send всем")
	require.NotContains(t, b.calls, "reply 1")
}
