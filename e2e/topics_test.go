package e2e

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/gotd/td/tg"
	"github.com/gotd/teled/teledtest"

	"github.com/gotd/cli/internal/client"
)

func TestForumTopics(t *testing.T) {
	srv := teledtest.NewMemory(t)
	biba := start(t, srv, bibaPhone, "Биба")
	boba := start(t, srv, bobaPhone, "Боба")
	biba.know(t, bobaPhone, "Боба")

	ch := biba.createChannel(t, "Форум", true, boba.user)
	forum := client.Channel(ch.ID)
	in := &tg.InputChannel{ChannelID: ch.ID, AccessHash: ch.AccessHash}

	res, err := biba.api.ChannelsToggleForum(biba.ctx(t), &tg.ChannelsToggleForumRequest{Channel: in, Enabled: true})
	require.NoError(t, err)
	biba.State().ApplyEntities(res.(*tg.Updates).Users, res.(*tg.Updates).Chats)
	_, err = biba.api.MessagesCreateForumTopic(biba.ctx(t), &tg.MessagesCreateForumTopicRequest{
		Peer: &tg.InputPeerChannel{ChannelID: ch.ID, AccessHash: ch.AccessHash}, Title: "Музыка", RandomID: 1,
	})
	require.NoError(t, err)

	// Boba sees the forum and its topics.
	boba.eventually(t, "forum", func() bool {
		p, ok := boba.State().Peer(forum)
		_, dialog := boba.State().Dialog(forum)
		return ok && p.Forum && dialog
	})
	require.NoError(t, boba.LoadTopics(boba.ctx(t), forum))
	topics := boba.State().Topics(forum)
	require.Len(t, topics, 2)
	music := topics[0]
	require.Equal(t, "Музыка", music.Title)
	require.Equal(t, "General", topics[1].Title)

	// Both open the topic; Boba posts to it.
	require.NoError(t, boba.LoadThread(boba.ctx(t), forum, music.ID, client.Around, 0))
	require.NoError(t, biba.LoadTopics(biba.ctx(t), forum))
	require.NoError(t, biba.LoadThread(biba.ctx(t), forum, music.ID, client.Around, 0))
	require.Len(t, biba.State().Thread(forum, music.ID).Messages, 1, "the topic's first message")

	require.NoError(t, boba.Send(boba.ctx(t), forum, "новая песня", music.ID))
	biba.eventually(t, "message in the topic", func() bool {
		return lastText(biba.State().Thread(forum, music.ID)) == "новая песня"
	})
	h := biba.State().Thread(forum, music.ID)
	last := h.Messages[len(h.Messages)-1]
	require.Equal(t, music.ID, last.TopicID)
	require.Zero(t, last.ReplyTo)
	got, _ := biba.State().Topic(forum, music.ID)
	require.Equal(t, 1, got.UnreadCount)

	// A message to General stays out of the topic.
	require.NoError(t, boba.Send(boba.ctx(t), forum, "всем привет", 0))
	require.NoError(t, biba.LoadThread(biba.ctx(t), forum, client.GeneralTopic, client.Around, 0))
	require.Equal(t, "всем привет", lastText(biba.State().Thread(forum, client.GeneralTopic)))
	require.Equal(t, "новая песня", lastText(biba.State().Thread(forum, music.ID)))

	// Biba reads the topic: Boba sees the read tick in it.
	require.NoError(t, biba.ReadTopic(biba.ctx(t), forum, music.ID, last.ID))
	got, _ = biba.State().Topic(forum, music.ID)
	require.Zero(t, got.UnreadCount)
	boba.eventually(t, "topic read outbox", func() bool {
		tp, ok := boba.State().Topic(forum, music.ID)
		return ok && tp.ReadOutboxMaxID >= last.ID
	})
}
