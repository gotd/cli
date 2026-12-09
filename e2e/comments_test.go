package e2e

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/gotd/td/tg"
	"github.com/gotd/teled/teledtest"

	"github.com/gotd/cli/internal/client"
)

func TestComments(t *testing.T) {
	srv := teledtest.NewMemory(t)
	biba := start(t, srv, bibaPhone, "Биба")
	boba := start(t, srv, bobaPhone, "Боба")
	biba.know(t, bobaPhone, "Боба")

	ch := biba.createChannel(t, "Новости", false, boba.user)
	gr := biba.createChannel(t, "Обсуждение", true, boba.user)
	news := client.Channel(ch.ID)
	_, err := biba.api.ChannelsSetDiscussionGroup(biba.ctx(t), &tg.ChannelsSetDiscussionGroupRequest{
		Broadcast: &tg.InputChannel{ChannelID: ch.ID, AccessHash: ch.AccessHash},
		Group:     &tg.InputChannel{ChannelID: gr.ID, AccessHash: gr.AccessHash},
	})
	require.NoError(t, err)

	boba.eventually(t, "the channel", func() bool {
		_, ok := boba.State().Dialog(news)
		return ok
	})
	require.NoError(t, boba.LoadHistory(boba.ctx(t), news, client.Around, 0))
	require.NoError(t, biba.Send(biba.ctx(t), news, "пост", 0))
	boba.follow(t, news, "the post", "пост")

	h := boba.State().History(news)
	post := h.Messages[len(h.Messages)-1]
	require.NotNil(t, post.Comments, "a post of a channel with a discussion group")
	require.Zero(t, post.Comments.Count)

	// Boba comments.
	group, root, err := boba.OpenComments(boba.ctx(t), news, post.ID)
	require.NoError(t, err)
	require.Equal(t, client.Channel(gr.ID), group)
	require.NoError(t, boba.LoadThread(boba.ctx(t), group, root, client.Around, 0))
	require.Empty(t, boba.State().Thread(group, root).Messages)
	require.NoError(t, boba.Send(boba.ctx(t), group, "отличный пост", root))
	boba.eventually(t, "own comment", func() bool {
		return lastText(boba.State().Thread(group, root)) == "отличный пост"
	})

	// Biba reads it in the thread and sees the count on the post.
	g, r, err := biba.OpenComments(biba.ctx(t), news, post.ID)
	require.NoError(t, err)
	require.Equal(t, group, g)
	require.Equal(t, root, r)
	require.NoError(t, biba.LoadThread(biba.ctx(t), group, root, client.Around, 0))
	th := biba.State().Thread(group, root)
	require.Equal(t, "отличный пост", lastText(th))
	comment := th.Messages[len(th.Messages)-1]
	require.Equal(t, root, comment.ReplyTo)
	require.Equal(t, root, comment.TopicID)

	require.NoError(t, biba.LoadHistory(biba.ctx(t), news, client.Around, 0))
	got, ok := biba.State().Message(news, post.ID)
	require.True(t, ok)
	require.Equal(t, 1, got.Comments.Count)
	require.True(t, got.Comments.Unread())

	require.NoError(t, biba.ReadTopic(biba.ctx(t), group, root, comment.ID))
	require.NoError(t, biba.LoadHistory(biba.ctx(t), news, client.Around, 0))
	got, _ = biba.State().Message(news, post.ID)
	require.False(t, got.Comments.Unread())
}
